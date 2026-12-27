package main

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/operators"
	"github.com/google/cel-go/common/types"
)

const (
	followupCondition  = "task.same_task && task.has_prior_turn"
	bootstrapCondition = "repo.is_new && scope.choice != 'one_known_edit'"
)

type localRule struct {
	id               string
	configured       bool
	weight           float64
	choices          map[string][3]float64
	inputs, needs    []string
	when             string
	defaultCondition bool
	condition        cel.Program
}

type localRubrics struct {
	cuts        [2]float64
	defaultSlot int
	topic       *topicPolicy
	escalation  escalationPolicy
	rules       []localRule // Dependencies precede their consumers.
	waves       [][]int     // Indices into rules, grouped by dependency depth.
}

var localRuleSpecs = map[string]struct {
	choices, inputs, needs []string
	when                   string
	topicChoices           map[string]string
}{
	"scope": {
		choices: []string{"one_known_edit", "specified_implementation", "open_investigation", "unclear"},
		inputs:  []string{"prompt_summary", "repo_profile", "task_state"},
		topicChoices: map[string]string{
			"one_known_edit": "quoted_fixture_edit", "open_investigation": "quoted_fixture_investigation",
		},
	},
	"followup": {
		choices: []string{"known_fix", "investigation", "unclear"},
		inputs:  []string{"prompt_summary", "repo_profile", "task_state"},
		when:    followupCondition,
		topicChoices: map[string]string{
			"known_fix": "quoted_known_fix", "investigation": "quoted_investigation",
		},
	},
	"bootstrap": {
		choices: []string{"actionable", "design_missing"},
		inputs:  []string{"prompt_summary", "specification_summary"},
		needs:   []string{"scope"},
		when:    bootstrapCondition,
	},
}

var conditionFacts = []string{"repo.is_new", "task.same_task", "task.has_prior_turn"}

func compileLocalRubrics(cuts [2]float64, defaultSlot int, rules []rulePolicy, topic *topicPolicy) (localRubrics, error) {
	graph := localRubrics{cuts: cuts, defaultSlot: defaultSlot, topic: topic}
	byID := make(map[string]localRule, len(rules))
	var weight float64
	for i, configured := range rules {
		rule, err := compileLocalRule(configured, topic != nil)
		if err != nil {
			return localRubrics{}, fmt.Errorf("rules entry %d: %w", i+1, err)
		}
		byID[rule.id] = rule
		weight += rule.weight
	}
	if math.IsInf(weight, 0) {
		return localRubrics{}, errors.New("rule weights must have a finite sum")
	}
	active, done := make(map[string]bool), make(map[string]bool)
	var visit func(localRule) error
	visit = func(rule localRule) error {
		if done[rule.id] {
			return nil
		}
		if active[rule.id] {
			return fmt.Errorf("rules.%s has a cyclic dependency", rule.id)
		}
		active[rule.id] = true
		for _, id := range rule.needs {
			dependency, ok := byID[id]
			if !ok {
				return fmt.Errorf("rules.%s.needs references a missing rule", rule.id)
			}
			if err := visit(dependency); err != nil {
				return err
			}
		}
		if err := rule.compileCondition(); err != nil {
			return fmt.Errorf("rules.%s.when: %w", rule.id, err)
		}
		graph.rules = append(graph.rules, rule)
		done[rule.id] = true
		delete(active, rule.id)
		return nil
	}
	for _, configured := range rules {
		if err := visit(byID[configured.ID]); err != nil {
			return localRubrics{}, err
		}
	}
	depth := make(map[string]int, len(graph.rules))
	for i, rule := range graph.rules {
		level := 0
		for _, dep := range rule.needs {
			level = max(level, depth[dep]+1)
		}
		depth[rule.id] = level
		if level == len(graph.waves) {
			graph.waves = append(graph.waves, nil)
		}
		graph.waves[level] = append(graph.waves[level], i)
	}
	return graph, nil
}

func compileLocalRule(rule rulePolicy, sensitive bool) (localRule, error) {
	spec, ok := localRuleSpecs[rule.ID]
	if !ok {
		return localRule{}, errors.New("id has no local rubric")
	}
	if rule.Evaluator != "" && rule.Evaluator != "local" && rule.Evaluator != "configured" {
		return localRule{}, errors.New("evaluator must be local or configured")
	}
	// Older policies can omit metadata for the built-in rubrics.
	inputs := rule.Inputs
	if inputs == nil {
		inputs = spec.inputs
	}
	for i, name := range inputs {
		if !slices.Contains(spec.inputs, name) || slices.Contains(inputs[:i], name) {
			return localRule{}, fmt.Errorf("%s.inputs contains an unknown or duplicate input", rule.ID)
		}
	}
	for _, name := range spec.inputs {
		if !slices.Contains(inputs, name) {
			return localRule{}, fmt.Errorf("%s.inputs is missing %s", rule.ID, name)
		}
	}
	needs := rule.Needs
	if needs == nil {
		needs = spec.needs
	}
	for i, id := range needs {
		if slices.Contains(needs[:i], id) {
			return localRule{}, fmt.Errorf("%s.needs contains a duplicate dependency", rule.ID)
		}
	}
	when := strings.TrimSpace(rule.When)
	if when == "" {
		when = spec.when
	}
	result := localRule{
		id: rule.ID, configured: rule.Evaluator != "local", weight: rule.Weight, inputs: inputs, needs: needs,
		when: when, defaultCondition: when == spec.when,
		choices: make(map[string][3]float64, len(spec.choices)),
	}
	for _, label := range spec.choices {
		vector := rule.Choices[label]
		if len(vector) < 2 || len(vector) == 3 && vector[2] > 0 {
			return localRule{}, fmt.Errorf("%s.choices must include an ordinary vector for %s", rule.ID, label)
		}
		result.choices[label] = [3]float64{vector[0], vector[1]}
	}
	if sensitive {
		for _, label := range spec.topicChoices {
			if vector := rule.Choices[label]; vector != nil {
				var scores [3]float64
				copy(scores[:], vector)
				result.choices[label] = scores
			}
		}
	}
	return result, nil
}

func (r *localRule) compileCondition() error {
	if r.when == "" {
		return nil
	}
	options := []cel.EnvOption{cel.ClearMacros(), cel.ParserExpressionSizeLimit(512), cel.ParserRecursionLimit(24)}
	fields := make(map[string]bool)
	labels := make(map[string]bool)
	for _, name := range conditionFacts {
		fields[name] = true
		options = append(options, cel.Variable(name, cel.BoolType))
	}
	for _, id := range r.needs {
		name := id + ".choice"
		fields[name] = true
		options = append(options, cel.Variable(name, cel.StringType))
		for _, label := range localRuleSpecs[id].choices {
			labels[label] = true
		}
	}
	env, err := cel.NewEnv(options...)
	if err != nil {
		return errors.New("could not initialize the condition evaluator")
	}
	parsed, issues := env.Parse(r.when)
	if issues.Err() != nil {
		return errors.New("invalid or oversized CEL expression")
	}
	if err := validateCondition(parsed.NativeRep().Expr(), fields, labels); err != nil {
		return err
	}
	checked, issues := env.Check(parsed)
	if issues.Err() != nil || checked.OutputType() != cel.BoolType {
		return errors.New("condition must be a well-typed Boolean expression")
	}
	r.when, err = cel.AstToString(parsed)
	if err == nil {
		r.condition, err = env.Program(checked, cel.CostLimit(128))
	}
	if err != nil {
		return errors.New("could not compile the CEL condition")
	}
	return nil
}

func validateCondition(expr ast.Expr, fields, labels map[string]bool) error {
	switch expr.Kind() {
	case ast.SelectKind:
		selectExpr := expr.AsSelect()
		if selectExpr.Operand().Kind() == ast.IdentKind &&
			fields[selectExpr.Operand().AsIdent()+"."+selectExpr.FieldName()] {
			return nil
		}
		return errors.New("unknown condition input or undeclared rule dependency")
	case ast.LiteralKind:
		switch value := expr.AsLiteral().(type) {
		case types.Bool:
			return nil
		case types.String:
			if labels[string(value)] {
				return nil
			}
			return errors.New("comparison uses an unknown dependency choice")
		}
	case ast.CallKind:
		call := expr.AsCall()
		if call.IsMemberFunction() {
			break
		}
		switch call.FunctionName() {
		case operators.LogicalNot, operators.LogicalAnd, operators.LogicalOr, operators.Equals, operators.NotEquals:
			for _, arg := range call.Args() {
				if err := validateCondition(arg, fields, labels); err != nil {
					return err
				}
			}
			return nil
		}
	}
	return errors.New("condition uses an unsupported CEL operation or input")
}
