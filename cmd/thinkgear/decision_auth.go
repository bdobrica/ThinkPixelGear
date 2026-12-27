package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"time"
)

const (
	decisionStore  = "/usr/bin/secret-tool"
	openAIKeyEnv   = "THINKGEAR_OPENAI_KEY_ENV"
	agentOpenAIKey = "OPENAI_API_KEY"
)

type decisionCredential struct {
	service string
	label   string
	env     string
}

func validDecisionKey(key string) bool {
	return len(key) > 0 && len(key) <= 1024 && strings.IndexFunc(key, func(r rune) bool {
		return r < '!' || r > '~'
	}) < 0
}

func openAICredentialEnv() string {
	if os.Getenv(openAIKeyEnv) == agentOpenAIKey {
		return agentOpenAIKey
	}
	return openAICredential
}

func loadOpenAICredential(ctx context.Context, store string) (key, source string) {
	return openAIDecisionCredential().load(ctx, store)
}

func openAIDecisionCredential() decisionCredential {
	return decisionCredential{"openai", "OpenAI Decisions", openAICredentialEnv()}
}

func (c decisionCredential) load(ctx context.Context, store string) (key, source string) {
	if value := strings.TrimSpace(os.Getenv(c.env)); value != "" {
		if validDecisionKey(value) {
			return value, "environment (" + c.env + ")"
		}
		return "", "invalid environment override"
	}
	cmd, err := c.storeCommand(ctx, store, "lookup")
	if err == nil {
		var data bytes.Buffer
		cmd.Stdout = &data
		if cmd.Run() == nil {
			if key := strings.TrimSpace(data.String()); validDecisionKey(key) {
				return key, "OS credential store"
			}
		}
	}
	return "", "unavailable"
}

func (c decisionCredential) storeCommand(ctx context.Context, store, action string) (*exec.Cmd, error) {
	info, err := os.Stat(store)
	if runtime.GOOS != "linux" || err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return nil, errors.New("OS credential store unavailable. Set " + c.env + " in ThinkPixelGear's environment")
	}
	args := []string{action}
	if action == "store" {
		args = append(args, "--label=ThinkPixelGear "+c.label)
	}
	cmd := exec.CommandContext(ctx, store, append(args, "application", "thinkgear", "service", c.service)...)
	cmd.Env = []string{}
	for _, name := range []string{"DBUS_SESSION_BUS_ADDRESS", "DISPLAY", "HOME", "LANG", "PATH", "XAUTHORITY", "XDG_RUNTIME_DIR"} {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	return cmd, nil
}

func manageDecisionCredential(command string, in io.Reader, out io.Writer, store string) error {
	action, provider, _ := strings.Cut(strings.TrimPrefix(command, "auth "), " ")
	credential := openAIDecisionCredential()
	if provider == "jev" {
		endpoint, selected := jevDestination()
		if endpoint == "" {
			return errors.New("unsupported JEV_BASE_URL")
		}
		credential = selected
	}
	return credential.manage(action, in, out, store)
}

func (c decisionCredential) manage(action string, in io.Reader, out io.Writer, store string) error {
	storeAction, status := "store", c.label+" credential saved."
	if action == "remove" {
		storeAction, status = "clear", c.label+" credential removed from the OS store."
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	cmd, err := c.storeCommand(ctx, store, storeAction)
	if err != nil {
		return err
	}
	if storeAction == "store" {
		key, err := readMaskedKey(ctx, in, out, c.label)
		if err != nil {
			return err
		}
		defer clear(key)
		if !validDecisionKey(string(key)) {
			return errors.New("enter one nonempty API key")
		}
		cmd.Stdin = bytes.NewReader(key)
	}
	// The store may display an unlock dialog. Its provider diagnostics can
	// contain credentials, so leave both child output streams disconnected.
	if err := cmd.Run(); err != nil {
		return errors.New("OS credential store operation failed. Check your Secret Service or set " + c.env + " in ThinkPixelGear's environment")
	}
	if strings.TrimSpace(os.Getenv(c.env)) != "" {
		status += " The environment override is still set."
	}
	_, err = fmt.Fprintln(out, status)
	return err
}

func readMaskedKey(ctx context.Context, in io.Reader, out io.Writer, label string) ([]byte, error) {
	terminal, ok := in.(*os.File)
	if !ok {
		return nil, errors.New("credential entry requires a terminal")
	}
	terminalCommand := func(args ...string) *exec.Cmd {
		cmd := exec.Command("/bin/stty", args...)
		cmd.Stdin, cmd.Env = terminal, []string{}
		return cmd
	}
	state, err := terminalCommand("-g").Output()
	if err != nil {
		return nil, errors.New("credential entry requires a terminal")
	}
	defer terminalCommand(strings.TrimSpace(string(state))).Run()
	if err := terminalCommand("-echo", "-echonl").Run(); err != nil {
		return nil, errors.New("could not disable terminal echo")
	}
	if _, err := fmt.Fprint(out, label+" API key: "); err != nil {
		return nil, err
	}
	defer fmt.Fprintln(out)
	input := make(chan []byte)
	go func() {
		scanner := bufio.NewScanner(terminal)
		scanner.Buffer(make([]byte, 1026), 1026)
		var key []byte
		if scanner.Scan() {
			key = bytes.Clone(scanner.Bytes())
			clear(scanner.Bytes())
		}
		select {
		case input <- key:
		case <-ctx.Done():
			clear(key)
		}
	}()
	select {
	case key := <-input:
		return key, nil
	case <-ctx.Done():
		return nil, errors.New("credential entry canceled")
	}
}

func printDecisionAuthStatus(path string, out io.Writer, store string) error {
	p, err := decisionCommandPolicy(path)
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	d, err := newDisclosureCheck(cwd, p.Sharing.ProtectedPaths)
	if err != nil {
		return err
	}
	fieldList := func(approved []string) string {
		if len(approved) > 0 && d.allowsDecisionPolicy(path, p.source) {
			return strings.Join(approved, ", ")
		}
		return "none"
	}
	source := func(c decisionCredential) string {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_, value := c.load(ctx, store)
		return value
	}
	jevSource := "unavailable (unsupported JEV_BASE_URL)"
	if endpoint, credential := jevDestination(); endpoint != "" {
		jevSource = source(credential) + " · " + endpoint
	}
	_, err = fmt.Fprintf(out, "Selected evaluator · %s\nOpenAI Decisions credential · %s\nOpenAI Decisions allowed fields · %s\nJev credential · %s\nJev allowed fields · %s\n",
		p.Router.DecisionProvider, source(openAIDecisionCredential()), fieldList(p.Sharing.OpenAI.RemoteFields), jevSource, fieldList(p.Sharing.Jev.RemoteFields))
	return err
}
