package main

import (
	"fmt"
	"os"

	"github.com/ProjAnvil/coffer/internal/tui"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func main() {
	if err := newRootCmd().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

var forceNoTUI bool

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "coffer",
		Short: "Manage encrypted secrets in one Git repo",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if useTUI() {
				return tui.Run("")
			}
			return cmd.Help()
		},
	}
	root.PersistentFlags().BoolVar(&forceNoTUI, "no-tui", false, "force line-mode CLI")
	root.AddCommand(initCmd(), addCmd(), setCmd(), verifyCmd(), listCmd(), searchCmd())
	return root
}

func useTUI() bool {
	if forceNoTUI || os.Getenv("COFFER_NO_TUI") != "" {
		return false
	}
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}
