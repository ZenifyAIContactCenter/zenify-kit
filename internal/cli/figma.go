package cli

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/exitcode"
	"github.com/ZenifyAIContactCenter/zenify-kit/internal/figmacache"
	"github.com/spf13/cobra"
)

func newFigmaCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "figma",
		Short: "Cache dữ liệu node Figma trên đĩa (status/record)", //znf:allow-lang
	}
	c.AddCommand(newFigmaStatusCmd())
	c.AddCommand(newFigmaRecordCmd())
	return c
}

// figmaStatusErr is the JSON element for a link that could not be resolved.
type figmaStatusErr struct {
	Link  string `json:"link"`
	Error string `json:"error"`
}

func newFigmaStatusCmd() *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:          "status <link>...",
		Short:        "Báo cache Figma của từng link: miss/partial/hit", //znf:allow-lang
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, links []string) error {
			if len(links) == 0 {
				return exitcode.New(exitcode.BadArgs, fmt.Errorf("figma status needs at least one link"))
			}
			root := figmacache.Root()
			out := cmd.OutOrStdout()
			results := make([]any, 0, len(links))
			bad := 0
			for _, l := range links {
				n, err := figmacache.ParseLink(l)
				var st figmacache.Status
				if err == nil {
					st, err = figmacache.Stat(root, n)
				}
				if err != nil {
					bad++
					results = append(results, figmaStatusErr{Link: l, Error: err.Error()})
					if !asJSON {
						fmt.Fprintf(out, "%s\terror: %v\n", l, err)
					}
					continue
				}
				results = append(results, st)
				if !asJSON {
					fmt.Fprintf(out, "%s\t%s\tdeep=%t\t%s\t%s\n", l, st.State, st.Deep, latestFetch(st), st.Dir)
				}
			}
			if asJSON {
				data, err := json.MarshalIndent(results, "", "  ")
				if err != nil {
					return err
				}
				fmt.Fprintln(out, string(data))
			}
			if bad > 0 {
				return exitcode.New(exitcode.BadArgs, fmt.Errorf("%d of %d figma links could not be resolved", bad, len(links)))
			}
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "In JSON thay vì bảng") //znf:allow-lang
	return c
}

// latestFetch is the newest fetched_at among a node's parts, or "-".
func latestFetch(st figmacache.Status) string {
	var ts []string
	for _, p := range st.Parts {
		ts = append(ts, p.FetchedAt)
	}
	if len(ts) == 0 {
		return "-"
	}
	sort.Strings(ts)
	return ts[len(ts)-1]
}

func newFigmaRecordCmd() *cobra.Command {
	var part, from, account string
	c := &cobra.Command{
		Use:          "record <link> --part <part> --from <file>",
		Short:        "Ghi một part Figma agent vừa lấy vào cache", //znf:allow-lang
		SilenceUsage: true,
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 1 {
				return exitcode.New(exitcode.BadArgs, fmt.Errorf("figma record takes exactly one link"))
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if part == "" || from == "" {
				return exitcode.New(exitcode.BadArgs, fmt.Errorf("--part and --from are required"))
			}
			p, err := figmacache.ParsePart(part)
			if err != nil {
				return exitcode.New(exitcode.BadArgs, err)
			}
			n, err := figmacache.ParseLink(args[0])
			if err != nil {
				return exitcode.New(exitcode.BadArgs, err)
			}
			root := figmacache.Root()
			if _, err := figmacache.Record(root, n, p, from, account, time.Now()); err != nil {
				return exitcode.New(exitcode.Fail, err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "recorded %s %s\n", p, figmacache.Dir(root, n))
			return nil
		},
	}
	c.Flags().StringVar(&part, "part", "", "Part cần ghi: metadata|screenshot|variables|design-context") //znf:allow-lang
	c.Flags().StringVar(&from, "from", "", "File chứa dữ liệu đã lấy")                                   //znf:allow-lang
	c.Flags().StringVar(&account, "account", "", "Tài khoản Figma đã lấy dữ liệu (tuỳ chọn)")            //znf:allow-lang
	return c
}
