package cmd

import (
	"errors"

	"github.com/abihf/video-upscaler/internal/task"
	"github.com/spf13/cobra"
)

func init() {
	var yes bool
	remove := &cobra.Command{
		Use:   "remove-upscaled <2160p-file> --yes",
		Short: "Permanently remove a 2160p copy with an exact 1080p sibling",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !yes || !cmd.Flags().Changed("yes") {
				return errors.New("refusing permanent removal without --yes")
			}
			return task.RemoveUpscaled(cmd.Context(), args[0])
		},
		DisableFlagsInUseLine: true,
		ValidArgsFunction:     cobra.FixedCompletions([]string{"mkv"}, cobra.ShellCompDirectiveFilterFileExt),
	}
	remove.Flags().BoolVar(&yes, "yes", false, "Confirm permanent removal")
	rootCmd.AddCommand(remove)
}
