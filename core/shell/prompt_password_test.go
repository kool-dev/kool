package shell

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/creack/pty"
)

// answerTerminal acts as the terminal behind master, with its keyboard: it
// types value once asked where the cursor is, which the prompt does after
// turning the echo off, and sends all it was asked to show when it closes
func answerTerminal(master, keyboard *os.File, value string) <-chan string {
	shown := make(chan string, 1)

	go func() {
		const whereIsTheCursor, here = "\x1b[6n", "\x1b[1;1R"
		var screen []byte
		answered := 0
		chunk := make([]byte, 1024)

		for {
			n, err := master.Read(chunk)
			screen = append(screen, chunk[:n]...)
			for ; answered < bytes.Count(screen, []byte(whereIsTheCursor)); answered++ {
				reply := here
				if answered == 0 {
					reply = value + "\n" + here
				}
				_, _ = keyboard.WriteString(reply)
			}
			if err != nil {
				shown <- string(screen)
				return
			}
		}
	}()

	return shown
}

func TestPromptPasswordAsksOnStderr(t *testing.T) {
	const typed = "made-up-value"

	master, tty, err := pty.Open()
	if err != nil {
		t.Fatalf("failed to open a terminal: %v", err)
	}
	defer func() { _ = master.Close() }()

	// stdout is another terminal with the same keyboard, so that a prompt
	// sent there is answered, and seen
	outMaster, outTTY, err := pty.Open()
	if err != nil {
		t.Fatalf("failed to open a terminal: %v", err)
	}
	defer func() { _ = outMaster.Close() }()

	screen, outScreen := answerTerminal(master, master, typed), answerTerminal(outMaster, master, typed)

	in, out, errOut := os.Stdin, os.Stdout, os.Stderr
	os.Stdin, os.Stdout, os.Stderr = tty, outTTY, tty
	value, err := NewPromptPassword().Password("Value of STRIPE_KEY")
	os.Stdin, os.Stdout, os.Stderr = in, out, errOut
	_ = tty.Close()
	_ = outTTY.Close()

	if err != nil || value != typed {
		t.Errorf("unexpected answer: %q %v", value, err)
	}
	if shown := <-screen; !strings.Contains(shown, "Value of STRIPE_KEY") || strings.Contains(shown, typed) {
		t.Errorf("expected the question on stderr, without what was typed, got %q", shown)
	}
	if shown := <-outScreen; shown != "" {
		t.Errorf("stdout is for the result, got %q", shown)
	}
}
