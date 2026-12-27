//go:build linux

package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func openTestPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("open /dev/ptmx unavailable: %v", err)
	}
	var unlock int32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), 0x40045431, uintptr(unsafe.Pointer(&unlock))); errno != 0 {
		master.Close()
		t.Skipf("TIOCSPTLCK unavailable: %v", errno)
	}
	var ptyNum uint32
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), 0x80045430, uintptr(unsafe.Pointer(&ptyNum))); errno != 0 {
		master.Close()
		t.Skipf("TIOCGPTN unavailable: %v", errno)
	}
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", ptyNum), os.O_RDWR, 0)
	if err != nil {
		master.Close()
		t.Skipf("open /dev/pts/%d unavailable: %v", ptyNum, err)
	}
	t.Cleanup(func() {
		slave.Close()
		master.Close()
	})
	return master, slave
}

func TestMultilinePreservesLongLineOverLinuxPTY(t *testing.T) {
	master, slave := openTestPTY(t)
	term := openPromptTerminal(slave, slave)
	if term == nil {
		t.Fatal("openPromptTerminal returned nil for a Linux PTY")
	}
	reader := bufio.NewReaderSize(slave, 4096)
	input := promptInput{
		scanner:  newReaderScanner(reader, maxPromptBytes),
		reader:   reader,
		terminal: term,
		out:      slave,
	}

	// Drain echoed output from the PTY master so writes never block on the kernel buffer.
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		_, _ = io.Copy(io.Discard, master)
	}()

	// Exceed Linux's 4,096-byte canonical line buffer (MAX_CANON).
	longLine := "prefix-" + strings.Repeat("x", 5009) + "-suffix"
	if len(longLine) != 5023 {
		t.Fatalf("unexpected test line length %d", len(longLine))
	}

	readDone := make(chan promptLine, 1)
	errDone := make(chan error, 1)
	go func() {
		line, err := input.readPrompt("thinkgear> ", slave)
		if err != nil {
			errDone <- err
			return
		}
		readDone <- line
	}()

	// Wait until the PTY enters noncanonical mode before writing /multiline and the 5,023-char line.
	payload := "/multiline\r" + longLine + "\r\nsecond line\r/end\r"
	deadline := time.Now().Add(5 * time.Second)
	for {
		var tios syscall.Termios
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, slave.Fd(), syscall.TCGETS, uintptr(unsafe.Pointer(&tios)))
		if errno == 0 && tios.Lflag&syscall.ICANON == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("PTY did not enter noncanonical mode")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := io.WriteString(master, payload); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-errDone:
		t.Fatalf("readPrompt failed: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for PTY /multiline completion")
	case got := <-readDone:
		want := longLine + "\nsecond line"
		if !got.ok || !got.multiline || got.text != want {
			t.Fatalf("PTY /multiline truncated or altered prompt: got len=%d (want %d), ok=%v, multiline=%v",
				len(got.text), len(want), got.ok, got.multiline)
		}
	}

	// Verify canonical mode is restored after /multiline finishes.
	var after syscall.Termios
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, slave.Fd(), syscall.TCGETS, uintptr(unsafe.Pointer(&after))); errno != 0 {
		t.Fatalf("TCGETS after readPrompt: %v", errno)
	}
	if after.Lflag&syscall.ICANON == 0 {
		t.Fatal("canonical mode was not restored after /multiline exited")
	}
	slave.Close()
	master.Close()
	<-drained
}
