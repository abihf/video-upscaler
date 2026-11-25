package activities

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/abihf/video-upscaler/internal/utils/ffprog"
)

func Upscale(ctx context.Context, inFile string, tmpDir string, fileInfo FileInfo, progress *ffprog.Progress) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cacheFile := getCacheFile(tmpDir)
	tmpOut := filepath.Join(tmpDir, "upscaled.mkv")

	// Create vspipe command
	vspipe := exec.CommandContext(ctx, "vspipe", "-c", "y4m",
		"-a", fmt.Sprintf("in=%s", inFile), "-a", fmt.Sprintf("cache=%s", cacheFile),
		"/upscale/script.py", "-")

	fps := "24000/1001"
	if val, ok := fileInfo["FPS"]; ok {
		val = strings.Split(val, " ")[0]
		if val != "" {
			fps = val
		}
	}

	// Create ffmpeg command
	ffmpeg := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-loglevel", "info", "-noautorotate",
		"-progress", "pipe:3", "-nostats",
		"-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709", // force b709
		"-i", "-",
		// video encoding settings
		"-c:v", "av1_nvenc",
		"-pix_fmt", "p010le",
		"-r", fps,
		"-preset", "p7",
		"-tune", "hq",
		"-rc", "vbr", "-cq", "18", "-b:v", "30M", "-maxrate:v", "40M", "-bufsize:v", "80M",
		"-multipass", "fullres",
		"-spatial-aq", "1", "-temporal-aq", "1", "-aq-strength", "6",
		"-rc-lookahead", "32",
		"-bf", "4", "-b_ref_mode", "middle",
		"-g", "240", "-keyint_min", "24",
		"-fflags", "+genpts",
		"-muxpreload", "0", "-muxdelay", "0", "-avoid_negative_ts", "make_zero", "-start_at_zero",
		"-y", tmpOut)

	// Create pipe between commands
	reader, writer, err := os.Pipe()
	if err != nil {
		return "", fmt.Errorf("failed to create pipe: %w", err)
	}
	defer reader.Close()
	defer writer.Close()
	ffmpeg.Stdin, vspipe.Stdout = reader, writer

	ffLog, err := os.OpenFile(filepath.Join(tmpDir, "ffmpeg.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return "", fmt.Errorf("failed to create ffmpeg log file: %w", err)
	}
	defer ffLog.Close() //nolint:errcheck
	ffmpeg.Stdout = ffLog
	ffmpeg.Stderr = ffLog
	vspipe.Stderr = ffLog
	if _, err := fmt.Fprintf(ffLog, "Running command: %s\n", ffmpeg.String()); err != nil {
		return "", fmt.Errorf("failed to write ffmpeg log header: %w", err)
	}
	defer fmt.Fprintf(ffLog, "\n-----------------------------\n") //nolint:errcheck

	ffmpeg.ExtraFiles = append(ffmpeg.ExtraFiles, progress.Writer)
	prepareCommand(vspipe)
	prepareCommand(ffmpeg)
	defer pinSpawner()()
	if err := vspipe.Start(); err != nil {
		return "", err
	}
	if err := ffmpeg.Start(); err != nil {
		cancel()
		_ = vspipe.Wait()
		return "", err
	}
	_ = reader.Close()
	_ = writer.Close()
	results := make(chan error, 2)
	for _, cmd := range []*exec.Cmd{vspipe, ffmpeg} {
		go func() {
			err := cmd.Wait()
			if err != nil {
				err = fmt.Errorf("%s: %w", cmd.Path, err)
			}
			results <- err
		}()
	}
	for range 2 {
		if waitErr := <-results; err == nil && waitErr != nil {
			err = waitErr
			cancel()
		}
	}
	if err != nil {
		return "", err
	}

	return tmpOut, nil
}
