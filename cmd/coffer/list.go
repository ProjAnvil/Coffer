package main

import (
	"fmt"
	"io"
	"regexp"
	"text/tabwriter"

	"github.com/ProjAnvil/coffer/internal/core"
	"github.com/ProjAnvil/coffer/internal/tui"
	"github.com/spf13/cobra"
)

type listOptions struct {
	page     int
	pageSize int
	all      bool
}

func addListFlags(cmd *cobra.Command, opts *listOptions) {
	cmd.Flags().IntVar(&opts.page, "page", 1, "page number (1-based)")
	cmd.Flags().IntVar(&opts.pageSize, "page-size", 20, "entries per page (0 = all)")
	cmd.Flags().BoolVar(&opts.all, "all", false, "show all entries on one page")
}

func listCmd() *cobra.Command {
	var opts listOptions
	cmd := &cobra.Command{
		Use:   "list",
		Short: "list remote vault key files",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runList(nil, opts, cmd.OutOrStdout(), "Coffer list")
		},
	}
	addListFlags(cmd, &opts)
	return cmd
}

func searchCmd() *cobra.Command {
	var opts listOptions
	cmd := &cobra.Command{
		Use:   "search <regex>",
		Short: "search remote vault key files by name regex",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			re, err := regexp.Compile(args[0])
			if err != nil {
				return fmt.Errorf("invalid regex %q: %w", args[0], err)
			}
			return runList(re, opts, cmd.OutOrStdout(), "Coffer search "+args[0])
		},
	}
	addListFlags(cmd, &opts)
	return cmd
}

func runList(re *regexp.Regexp, opts listOptions, out io.Writer, title string) error {
	cfg, err := core.LoadConfig()
	if err != nil {
		return err
	}
	entries, err := core.ListRemote(core.NewClient(cfg))
	if err != nil {
		return err
	}
	entries = core.SearchRemote(entries, re)
	if len(entries) == 0 {
		fmt.Fprintln(out, "no matching key files")
		return nil
	}
	if opts.all {
		opts.pageSize = 0
	}
	if useTUI() {
		return tui.RunPager(title, pagerRows(entries), opts.pageSize)
	}
	page, err := core.Paginate(entries, opts.page, opts.pageSize)
	if err != nil {
		return err
	}
	printPage(out, page)
	return nil
}

func printPage(out io.Writer, page core.Page) {
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "PROFILE\tFIELD\tKIND\tSIZE\tNAME")
	for _, e := range page.Items {
		vf := core.ParseVaultName(e.Name)
		profile, field := vf.Profile, vf.Field
		if profile == "" {
			profile = "-"
		}
		if field == "" {
			field = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\n", profile, field, vf.Kind, e.Size, e.Name)
	}
	_ = tw.Flush()
	if page.Page == 1 && len(page.Items) == page.Total {
		fmt.Fprintf(out, "%d entries\n", page.Total)
		return
	}
	fmt.Fprintf(out, "page %d/%d, showing %d-%d of %d\n",
		page.Page, page.Pages, page.First(), page.Last(), page.Total)
	if page.Page < page.Pages {
		fmt.Fprintf(out, "next: --page %d\n", page.Page+1)
	}
	if page.Page > 1 {
		fmt.Fprintf(out, "prev: --page %d\n", page.Page-1)
	}
}

func pagerRows(entries []core.RemoteEntry) []tui.Row {
	rows := make([]tui.Row, 0, len(entries))
	for _, e := range entries {
		vf := core.ParseVaultName(e.Name)
		rows = append(rows, tui.Row{
			Profile: vf.Profile,
			Field:   vf.Field,
			Kind:    vf.Kind,
			Size:    e.Size,
			Name:    e.Name,
		})
	}
	return rows
}
