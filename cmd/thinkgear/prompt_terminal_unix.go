//go:build unix

package main

import (
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
)

const (
	enablePromptModes  = "\x1b[?2004h\x1b[>4;1m"
	disablePromptModes = "\x1b[?2004l\x1b[>4;0m"
)

type promptTerminal struct {
	in   *os.File
	out  io.Writer
	stty string
}

func openPromptTerminal(in io.Reader, out io.Writer) *promptTerminal {
	inFile, ok := in.(*os.File)
	if !ok {
		return nil
	}
	outFile, ok := out.(*os.File)
	if !ok {
		return nil
	}
	inInfo, err := inFile.Stat()
	if err != nil || inInfo.Mode()&os.ModeCharDevice == 0 {
		return nil
	}
	outInfo, err := outFile.Stat()
	if err != nil || outInfo.Mode()&os.ModeCharDevice == 0 {
		return nil
	}
	stty, err := findSttyBinary()
	if err != nil {
		return nil
	}
	cmd := sttyCommand(stty, inFile, "-g")
	if _, err := cmd.Output(); err != nil {
		return nil
	}
	return &promptTerminal{in: inFile, out: outFile, stty: stty}
}

func findSttyBinary() (string, error) {
	for _, candidate := range []string{"/bin/stty", "/usr/bin/stty"} {
		info, err := os.Stat(candidate)
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
			return candidate, nil
		}
	}
	return exec.LookPath("stty")
}

func sttyCommand(binary string, terminal *os.File, args ...string) *exec.Cmd {
	cmd := exec.Command(binary, args...)
	cmd.Stdin = terminal
	cmd.Env = []string{}
	return cmd
}

func (t *promptTerminal) enterRaw() (func(), error) {
	state, err := sttyCommand(t.stty, t.in, "-g").Output()
	if err != nil {
		return nil, err
	}
	saved := strings.TrimSpace(string(state))
	if err := sttyCommand(t.stty, t.in, "-icanon", "-echo", "-icrnl", "-ixon", "-isig", "min", "1", "time", "0").Run(); err != nil {
		return nil, err
	}
	_, _ = io.WriteString(t.out, enablePromptModes)
	var once sync.Once
	return func() {
		once.Do(func() {
			_, _ = io.WriteString(t.out, disablePromptModes)
			_ = sttyCommand(t.stty, t.in, saved).Run()
		})
	}, nil
}
