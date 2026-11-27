package activities

import (
	"bufio"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

/*
FileInfo is map describing the file. example:

	{
	  "Alpha": "No",
	  "Bits": "10",
	  "Color Family": "YUV",
	  "FPS": "24000/1001 (23.976 fps)",
	  "Format Name": "YUV420P10",
	  "Frames": "35965",
	  "Height": "2160",
	  "Output Index": "0",
	  "Sample Type": "Integer",
	  "SubSampling H": "1",
	  "SubSampling W": "1",
	  "Type": "Video",
	  "Width": "3840"
	}
*/
type FileInfo map[string]string

func Info(ctx context.Context, inFile, cacheFile, tmpDir string) (FileInfo, error) {
	log, err := openEncodeLog(tmpDir)
	if err != nil {
		return nil, fmt.Errorf("failed to open ffmpeg log file: %w", err)
	}
	defer log.Close()

	// Create vspipe command
	vspipe := exec.CommandContext(ctx, "vspipe", "-i",
		"-a", fmt.Sprintf("in=%s", inFile), "-a", fmt.Sprintf("cache=%s", cacheFile),
		"/upscale/script.py")
	vspipe.Stderr = log

	prepareCommand(vspipe)
	defer pinSpawner()()
	stdout, err := vspipe.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to probe with vspipe: %w", err)
	}
	result := make(FileInfo, 14)
	br := bufio.NewScanner(strings.NewReader(string(stdout)))
	for br.Scan() {
		if key, value, ok := strings.Cut(br.Text(), ":"); ok {
			result[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	return result, br.Err()
}
