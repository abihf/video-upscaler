package cmd

import (
	"strings"
	"testing"
)

func TestClientCommandSafety(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"add", "a.1080p.mkv", "b.2160p.mkv"}, "accepts 1 arg"},
		{[]string{"remove-upscaled", "b.2160p.mkv"}, "--yes"},
	} {
		rootCmd.SetArgs(tc.args)
		err := rootCmd.Execute()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%v: got %v, want %q", tc.args, err, tc.want)
		}
	}
	t.Cleanup(func() { rootCmd.SetArgs(nil) })
}
