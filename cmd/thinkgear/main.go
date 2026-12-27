package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"text/tabwriter"
	"time"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, out, errOut io.Writer) int {
	const usage = "Usage: thinkgear codex\nList the installed Codex App Server's models and reasoning efforts.\n"
	help := []string{"-h", "--help", "help"}
	switch {
	case len(args) == 0,
		len(args) == 1 && slices.Contains(help, args[0]),
		len(args) == 2 && args[0] == "codex" && slices.Contains(help, args[1]):
		fmt.Fprint(out, usage)
		return 0
	case len(args) != 1 || args[0] != "codex":
		fmt.Fprint(errOut, usage)
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	models, err := codexCatalog(ctx)
	if err == nil {
		err = printCatalog(out, models)
	}
	if err != nil {
		fmt.Fprintf(errOut, "thinkgear codex: %v\n", err)
		return 1
	}
	return 0
}

func printCatalog(out io.Writer, models []catalogModel) error {
	if len(models) == 0 {
		_, err := fmt.Fprintln(out, "No models advertised.")
		return err
	}

	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "MODEL ID\tSUPPORTED EFFORTS\tDEFAULT EFFORT")
	for _, model := range models {
		efforts := make([]string, 0, len(model.SupportedEfforts))
		for _, option := range model.SupportedEfforts {
			efforts = append(efforts, option.Effort)
		}
		fmt.Fprintf(table, "%s\t%s\t%s\n", model.ID, strings.Join(efforts, ", "), model.DefaultEffort)
	}
	return table.Flush()
}
