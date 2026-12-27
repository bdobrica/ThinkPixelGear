package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"text/tabwriter"
)

type modelEfforts struct {
	levels        []string
	nativeDefault string
}

func configureOrdinarySlots(path string, p *policy, models []catalogModel, input *bufio.Scanner, out, prompts io.Writer) (ordinaryBindings, error) {
	catalog := make(map[string]modelEfforts)
	for _, model := range models {
		var levels []string
		for _, option := range model.SupportedEfforts {
			if validBindingValue(option.Effort) && !slices.Contains(levels, option.Effort) {
				levels = append(levels, option.Effort)
			}
		}
		if validBindingValue(model.ID) && len(levels) > 0 {
			if _, duplicate := catalog[model.ID]; duplicate {
				return ordinaryBindings{}, errors.New("Codex catalog contains a duplicate model ID")
			}
			catalog[model.ID] = modelEfforts{levels: levels, nativeDefault: model.DefaultEffort}
		}
	}
	if len(catalog) == 0 {
		return ordinaryBindings{}, errors.New("Codex did not advertise any model with supported reasoning efforts")
	}
	ids := slices.Sorted(maps.Keys(catalog))

	resolved := p.Models.ordinaryBindings
	for i, binding := range resolved.inOrder() {
		slot := ordinarySlots[i]
		if _, found := catalog[binding.ID]; !found {
			if _, err := fmt.Fprintf(prompts, "%s slot: %q is unavailable. Advertised models: %s\n", slot, binding.ID, strings.Join(ids, ", ")); err != nil {
				return ordinaryBindings{}, err
			}
			choice, err := readSetupChoice(input, prompts, "Model ID", ids, false)
			if err != nil {
				return ordinaryBindings{}, err
			}
			binding.ID = choice[0]
		}

		efforts := catalog[binding.ID]
		var missing []string
		for _, level := range binding.ReasoningLevels {
			if !slices.Contains(efforts.levels, level) {
				missing = append(missing, level)
			}
		}
		if len(missing) > 0 {
			if _, err := fmt.Fprintf(prompts, "%s slot: %s does not advertise %s. Advertised efforts: %s\n", slot, binding.ID, strings.Join(missing, ", "), strings.Join(efforts.levels, ", ")); err != nil {
				return ordinaryBindings{}, err
			}
			choice, err := readSetupChoice(input, prompts, "Effort ladder (least to most, space-separated)", efforts.levels, true)
			if err != nil {
				return ordinaryBindings{}, err
			}
			binding.ReasoningLevels = choice
		}

		defaultEffort := binding.DefaultReasoning
		if defaultEffort == "" && len(binding.ReasoningLevels) == 0 {
			defaultEffort = efforts.nativeDefault
		}
		if !slices.Contains(efforts.levels, defaultEffort) {
			if _, err := fmt.Fprintf(prompts, "%s slot: the default effort is unavailable. Advertised efforts: %s\n", slot, strings.Join(efforts.levels, ", ")); err != nil {
				return ordinaryBindings{}, err
			}
			choice, err := readSetupChoice(input, prompts, "Default effort", efforts.levels, false)
			if err != nil {
				return ordinaryBindings{}, err
			}
			binding.DefaultReasoning = choice[0]
		}
	}

	saved, err := saveBindingChanges(path, *p, resolved)
	if err != nil {
		return ordinaryBindings{}, err
	}
	if saved {
		p.Models.ordinaryBindings = resolved
		if _, err := fmt.Fprintf(out, "Saved ordinary slot remaps to %s\n", path); err != nil {
			return ordinaryBindings{}, err
		}
	}
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "SLOT\tMODEL ID\tEFFORT LADDER\tDEFAULT EFFORT")
	for i, binding := range resolved.inOrder() {
		levels := strings.Join(binding.ReasoningLevels, ", ")
		if levels == "" {
			levels = "fixed"
		}
		defaultEffort := binding.DefaultReasoning
		if defaultEffort == "" {
			binding.DefaultReasoning = catalog[binding.ID].nativeDefault
			defaultEffort = binding.DefaultReasoning + " (native)"
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", ordinarySlots[i], binding.ID, levels, defaultEffort)
	}
	return resolved, table.Flush()
}

func readSetupChoice(in *bufio.Scanner, out io.Writer, label string, allowed []string, multiple bool) ([]string, error) {
	for {
		if _, err := fmt.Fprintf(out, "%s (Enter to cancel): ", label); err != nil {
			return nil, err
		}
		if !in.Scan() {
			if err := in.Err(); err != nil {
				return nil, fmt.Errorf("read slot setup: %w", err)
			}
			return nil, errors.New("slot setup canceled")
		}
		values := strings.Fields(in.Text())
		if len(values) == 0 {
			return nil, errors.New("slot setup canceled")
		}
		valid := multiple || len(values) == 1
		for i, value := range values {
			valid = valid && slices.Contains(allowed, value) && !slices.Contains(values[:i], value)
		}
		if valid {
			return values, nil
		}
		if _, err := fmt.Fprintln(out, "Choose from the advertised options."); err != nil {
			return nil, err
		}
	}
}
