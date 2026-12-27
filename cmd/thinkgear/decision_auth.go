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
	openAIStore    = "/usr/bin/secret-tool"
	openAIKeyEnv   = "THINKGEAR_OPENAI_KEY_ENV"
	agentOpenAIKey = "OPENAI_API_KEY"
)

var openAIStoreAttributes = []string{"application", "thinkgear", "service", "openai"}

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
	name := openAICredentialEnv()
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		if validDecisionKey(value) {
			return value, "environment (" + name + ")"
		}
		return "", "invalid environment override"
	}
	cmd, err := credentialStoreCommand(ctx, store, "lookup")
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

func credentialStoreCommand(ctx context.Context, store, action string) (*exec.Cmd, error) {
	info, err := os.Stat(store)
	if runtime.GOOS != "linux" || err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return nil, errors.New("OS credential store unavailable. Set " + openAICredential + " in ThinkPixelGear's environment")
	}
	args := []string{action}
	if action == "store" {
		args = append(args, "--label=ThinkPixelGear OpenAI Decisions")
	}
	cmd := exec.CommandContext(ctx, store, append(args, openAIStoreAttributes...)...)
	cmd.Env = []string{}
	for _, name := range []string{"DBUS_SESSION_BUS_ADDRESS", "DISPLAY", "HOME", "LANG", "PATH", "XAUTHORITY", "XDG_RUNTIME_DIR"} {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	return cmd, nil
}

func manageOpenAICredential(command string, in io.Reader, out io.Writer, store string) error {
	action := "store"
	if command == "auth remove openai" {
		action = "clear"
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	cmd, err := credentialStoreCommand(ctx, store, action)
	if err != nil {
		return err
	}
	if action == "store" {
		key, err := readMaskedKey(ctx, in, out)
		if err != nil {
			return err
		}
		defer clear(key)
		if !validDecisionKey(string(key)) {
			return errors.New("enter one nonempty OpenAI API key")
		}
		cmd.Stdin = bytes.NewReader(key)
	}
	// The store may display an unlock dialog. Its provider diagnostics can
	// contain credentials, so leave both child output streams disconnected.
	if err := cmd.Run(); err != nil {
		return errors.New("OS credential store operation failed. Check your Secret Service or set " + openAICredential + " in ThinkPixelGear's environment")
	}
	status := "OpenAI Decisions credential saved."
	if action == "clear" {
		status = "OpenAI Decisions credential removed from the OS store."
	}
	if strings.TrimSpace(os.Getenv(openAICredentialEnv())) != "" {
		status += " The environment override is still set."
	}
	_, err = fmt.Fprintln(out, status)
	return err
}

func readMaskedKey(ctx context.Context, in io.Reader, out io.Writer) ([]byte, error) {
	terminal, ok := in.(*os.File)
	if !ok {
		return nil, errors.New("auth set openai requires a terminal")
	}
	terminalCommand := func(args ...string) *exec.Cmd {
		cmd := exec.Command("/bin/stty", args...)
		cmd.Stdin, cmd.Env = terminal, []string{}
		return cmd
	}
	state, err := terminalCommand("-g").Output()
	if err != nil {
		return nil, errors.New("auth set openai requires a terminal")
	}
	defer terminalCommand(strings.TrimSpace(string(state))).Run()
	if err := terminalCommand("-echo").Run(); err != nil {
		return nil, errors.New("could not disable terminal echo")
	}
	if _, err := fmt.Fprint(out, "OpenAI Decisions API key: "); err != nil {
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
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, source := loadOpenAICredential(ctx, store)
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	d, err := newDisclosureCheck(cwd, p.Sharing.ProtectedPaths)
	if err != nil {
		return err
	}
	fields := "none"
	if approved := p.Sharing.OpenAI.RemoteFields; len(approved) > 0 && d.allowsDecisionPolicy(path, p.source) {
		fields = strings.Join(approved, ", ")
	}
	_, err = fmt.Fprintf(out, "Selected evaluator · %s\nOpenAI Decisions credential · %s\nOpenAI Decisions allowed fields · %s\n", p.Router.DecisionProvider, source, fields)
	return err
}
