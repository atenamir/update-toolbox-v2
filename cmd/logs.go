package cmd

import (
	"bufio"
	"github.com/spf13/cobra"
)

// newLogsCmd renders the same support table for an existing log stream,
// including API-triggered updates. It never opens a client-supplied path.
func newLogsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logs",
		Short: "Render timestamped update logs from standard input as a support table",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			view := newUpdateTable(cmd.OutOrStdout())
			view.showID = true
			defer view.Close()
			scanner := bufio.NewScanner(cmd.InOrStdin())
			scanner.Buffer(make([]byte, 4096), 64<<10)
			for scanner.Scan() {
				if err := cmd.Context().Err(); err != nil {
					return err
				}
				view.WriteLine(scanner.Text())
			}
			return scanner.Err()
		},
	}
}
