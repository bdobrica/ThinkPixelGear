package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"reflect"
	"slices"
	"strings"
	"text/tabwriter"
	"time"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == codexShadowCommand {
		recordCodexShadow(os.Stdin)
		return
	}
	if len(os.Args) == 2 && os.Args[1] == openCodeAdmissionCommand {
		runOpenCodeAdmission(os.Stdin, os.Stdout)
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "__private-runtime" {
		os.Exit(privateRuntimeMain(os.Args[2:]))
	}
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, out, errOut io.Writer) int {
	const usage = `Usage: thinkgear [--config FILE] codex [--private|--single-request|--save|--resume SESSION_ID]
       thinkgear codex --catalog
       thinkgear [--config FILE] tree [--json|--mermaid]
       thinkgear [--config FILE] explain --last|DECISION_ID [--json|--mermaid]
       thinkgear [--config FILE] replay [--last|DECISION_ID]
       thinkgear watch [--json]
       thinkgear stats
       thinkgear history clear
       thinkgear install|uninstall codex|opencode
       thinkgear [--config FILE] decisions use jev|openai|local
       thinkgear [--config FILE] auth status
       thinkgear auth set|remove jev|openai
       thinkgear [--config FILE] doctor
       thinkgear doctor opencode
       thinkgear [--config FILE] config init|path|validate

codex           Check ordinary slots and open a Codex session.
codex --private Open a verified offline session or hold input.
codex --single-request Submit the selection with the prompt in one request.
codex --save    Keep a resumable ordinary conversation and task checkpoint.
codex --resume  Reopen a saved ordinary session for this checkout.
codex --catalog List the installed Codex App Server's models and efforts.
tree            Show the configured routing tree offline.
explain         Show a saved decision for the current checkout.
replay          Compare saved decisions with a revised policy offline.
watch           Follow live decisions and shadow recommendations for the current checkout.
stats           Compare saved ordinary turns, fixed-slot baselines and host usage.
history clear   Delete saved decisions for the current checkout.
install codex   Register the recommendation-only Codex hook for review.
uninstall codex Remove ThinkPixelGear's Codex hook registration.
install opencode   Install the bundled OpenCode V2 plugin.
uninstall opencode Remove the bundled OpenCode V2 plugin.
decisions use   Choose Jev, OpenAI Decisions or local scoring.
auth            Manage Jev and OpenAI Decisions credentials.
doctor          Report OpenCode compatibility and verify the offline private profile.
doctor opencode Report the observed OpenCode hook and model catalog.
config init     Create the default user policy if it is absent.
config path     Print the user policy path.
config validate Check the user policy offline.
`
	var explicitPath string
	if len(args) > 0 && args[0] == "--config" {
		if len(args) < 3 || args[1] == "" {
			fmt.Fprint(errOut, usage)
			return 2
		}
		explicitPath, args = args[1], args[2:]
	}

	help := []string{"-h", "--help", "help"}
	args, format := inspectionArguments(args)
	var command string
	switch {
	case len(args) == 0,
		len(args) == 1 && slices.Contains(help, args[0]),
		len(args) == 2 && slices.Contains([]string{"codex", "config", "tree", "explain", "watch", "stats", "replay"}, args[0]) && slices.Contains(help, args[1]):
		fmt.Fprint(out, usage)
		return 0
	case slices.Equal(args, []string{"config", "path"}):
		command = "config path"
	case slices.Equal(args, []string{"config", "init"}):
		command = "config init"
	case slices.Equal(args, []string{"config", "validate"}):
		command = "config validate"
	case slices.Equal(args, []string{"tree"}):
		command = "tree"
	case len(args) == 2 && args[0] == "explain" && (args[1] == "--last" || historyLookupID.MatchString(args[1])):
		command = "explain " + args[1]
	case slices.Equal(args, []string{"replay"}):
		command = "replay"
	case len(args) == 2 && args[0] == "replay" && (args[1] == "--last" || historyLookupID.MatchString(args[1])):
		command = "replay " + args[1]
	case slices.Equal(args, []string{"history", "clear"}):
		command = "history clear"
	case explicitPath == "" && slices.Equal(args, []string{"watch"}):
		command = "watch"
	case explicitPath == "" && slices.Equal(args, []string{"stats"}):
		command = "stats"
	case explicitPath == "" && slices.Equal(args, []string{"install", "codex"}):
		command = "install codex"
	case explicitPath == "" && slices.Equal(args, []string{"uninstall", "codex"}):
		command = "uninstall codex"
	case explicitPath == "" && len(args) == 2 && args[1] == "opencode" &&
		(args[0] == "install" || args[0] == "uninstall" || args[0] == "doctor"):
		command = strings.Join(args, " ")
	case slices.Equal(args, []string{"auth", "status"}):
		command = "auth status"
	case explicitPath == "" && len(args) == 3 && args[0] == "auth" && (args[2] == "openai" || args[2] == "jev") &&
		(args[1] == "set" || args[1] == "remove"):
		command = strings.Join(args, " ")
	case len(args) == 3 && args[0] == "decisions" && args[1] == "use" &&
		(args[2] == "local" || args[2] == "jev" || args[2] == "openai"):
		command = strings.Join(args, " ")
	case slices.Equal(args, []string{"doctor"}):
		command = "doctor"
	case slices.Equal(args, []string{"codex"}):
		command = "codex"
	case slices.Equal(args, []string{"codex", "--private"}):
		command = "codex --private"
	case slices.Equal(args, []string{"codex", "--single-request"}):
		command = "codex --single-request"
	case slices.Equal(args, []string{"codex", "--save"}):
		command = "codex --save"
	case len(args) == 3 && args[0] == "codex" && args[1] == "--resume" && savedSessionID.MatchString(args[2]):
		command = "codex --resume " + args[2]
	case slices.Equal(args, []string{"codex", "--catalog"}) && explicitPath == "":
		command = "codex --catalog"
	default:
		fmt.Fprint(errOut, usage)
		return 2
	}

	var err error
	if format == inspectionText {
		err = runCommand(command, explicitPath, os.Stdin, out, errOut)
	} else {
		err = runInspection(command, explicitPath, out, format)
	}
	if err != nil {
		fmt.Fprintf(errOut, "thinkgear %s: %v\n", command, err)
		return 1
	}
	return 0
}

func runCommand(command, explicitPath string, in io.Reader, out, prompts io.Writer) error {
	if command == "tree" || command == "watch" || strings.HasPrefix(command, "explain ") {
		return runInspection(command, explicitPath, out, inspectionText)
	}
	if name, lookup, _ := strings.Cut(command, " "); name == "replay" {
		return printReplay(out, explicitPath, lookup)
	}
	if command == "history clear" {
		return clearDecisionHistory(out)
	}
	if command == "stats" {
		return printDecisionStats(out)
	}
	if command == "install codex" || command == "uninstall codex" {
		return configureCodexHook(out, command == "install codex")
	}
	if command == "install opencode" || command == "uninstall opencode" {
		return configureOpenCodePlugin(out, command == "install opencode")
	}
	if command == "doctor" || command == "doctor opencode" {
		if err := printOpenCodeDoctor(out); err != nil || command == "doctor opencode" {
			return err
		}
	}
	if command == "codex --catalog" {
		models, err := loadCodexCatalog()
		if err != nil {
			return err
		}
		return printCatalog(out, models)
	}
	if strings.HasPrefix(command, "auth set ") || strings.HasPrefix(command, "auth remove ") {
		return manageDecisionCredential(command, in, out, decisionStore)
	}
	path, err := configPath(explicitPath)
	if err != nil {
		return err
	}
	if command == "auth status" {
		return printDecisionAuthStatus(path, out, decisionStore)
	}
	if provider, ok := strings.CutPrefix(command, "decisions use "); ok {
		return useDecisions(path, provider, in, out, decisionStore)
	}
	if command == "config path" {
		_, err := fmt.Fprintln(out, path)
		return err
	}
	if command == "doctor" {
		return runDoctor(path, out)
	}
	if command == "config validate" {
		if _, err := readPolicy(path); err != nil {
			return err
		}
		_, err := fmt.Fprintf(out, "Valid policy at %s\n", path)
		return err
	}
	p, err := initializePolicy(path)
	if err != nil {
		return err
	}
	if command == "config init" {
		_, err := fmt.Fprintln(out, path)
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("determine the working directory: %w", err)
	}
	disclosure, err := newDisclosureCheck(cwd, p.Sharing.ProtectedPaths)
	if err != nil {
		return err
	}
	lock, err := privateLockPath(disclosure)
	if err != nil {
		return err
	}
	locked, lockErr := privateLockPresent(lock)
	var input lineScanner
	var inputReader *bufio.Reader
	terminal := openPromptTerminal(in, out)
	if terminal != nil {
		inputReader = bufio.NewReaderSize(in, 4096)
		input = newReaderScanner(inputReader, maxPromptBytes)
	} else {
		scanner := bufio.NewScanner(in)
		scanner.Buffer(make([]byte, 4096), maxPromptBytes)
		input = scanner
	}
	session := promptSession{
		disclosure:       disclosure,
		checkoutHold:     disclosure.checkCheckout(),
		privateRequested: command == "codex --private",
		singleRequest:    command == "codex --single-request",
		policyPath:       path,
		currentPolicy:    p,
		classifierClient: classifierHTTPClient,
		cwd:              cwd,
		privateLock:      lock,
		recordHistory:    true,
		saveSession:      command == "codex --save",
		terminal:         terminal,
		inputReader:      inputReader,
	}
	defer session.closeOrdinary()
	defer session.releasePrivacyGuard()
	defer session.closePrivate()
	if command == "codex --private" && lockErr == nil {
		session.requestPrivacy()
	} else if locked {
		session.enterPrivacyHold()
		session.privateProblem = "Reset or start a fresh private session"
		if lockErr != nil {
			session.privateProblem = lockErr.Error()
		}
	}
	var configured ordinaryBindings
	session.setupOrdinary = func(current policy) error {
		if session.server != nil && reflect.DeepEqual(configured, current.Models.ordinaryBindings) {
			return nil
		}
		if session.server == nil {
			server, err := openAppServer(context.Background(), !session.singleRequest)
			if err != nil {
				return err
			}
			session.server = server
			session.catalog, err = server.catalog()
			if err != nil {
				return err
			}
		}
		bindings, err := configureOrdinarySlots(path, &current, session.catalog, input, out, prompts)
		if err != nil {
			return err
		}
		session.bindings = bindings
		configured = current.Models.ordinaryBindings
		return nil
	}
	if id, resume := strings.CutPrefix(command, "codex --resume "); resume {
		if err := session.resumeOrdinary(id); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(out, session.resumeStatus()); err != nil {
			return err
		}
	} else if session.holdReason() == "" {
		if err := session.setupOrdinary(p); err != nil {
			return err
		}
	}
	return session.run(input, out)
}

func runInspection(command, explicitPath string, out io.Writer, format inspectionFormat) error {
	switch command {
	case "tree":
		return printTree(out, explicitPath, format)
	case "watch":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		return watchDecisionHistory(ctx, out, format)
	default:
		return printRecordedDecision(out, explicitPath, strings.TrimPrefix(command, "explain "), format)
	}
}

func loadCodexCatalog() ([]catalogModel, error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	return codexCatalog(ctx)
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
