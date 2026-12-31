package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"strings"
	"time"
)

var errNo = errors.New("you didn't confirm it. Nothing was changed")

// asker makes sure that somebody read what they agree to. There is no option
// to skip it on purpose.
type asker struct {
	in  *bufio.Reader
	out io.Writer
	now func() time.Time
}

func newAsker() (*asker, error) {
	if st, err := os.Stdin.Stat(); err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return nil, errors.New("flashing needs a person at the keyboard. Run it in a terminal window, without piping answers into it")
	}
	return &asker{bufio.NewReader(os.Stdin), os.Stdout, time.Now}, nil
}

func (a *asker) line() (string, error) {
	s, err := a.in.ReadString('\n')
	if err != nil && s == "" {
		return "", errNo
	}
	return strings.TrimSpace(s), nil
}

// typed shows a text and wants exactly these words back, not sooner than it
// takes to read them.
func (a *asker) typed(text, want string, read time.Duration) error {
	for range 3 {
		fmt.Fprintf(a.out, "\n%s\n\nType exactly:  %s\nAnything else stops here.\n> ", strings.TrimSpace(text), want)
		start := a.now()
		got, err := a.line()
		if err != nil {
			return err
		}
		if got != want {
			return errNo
		}
		if took := a.now().Sub(start); took < read {
			fmt.Fprintf(a.out, "\nThat took you %d seconds. Nobody reads that fast. Read it again.\n", int(took.Seconds()))
			continue
		}
		return nil
	}
	return errNo
}

// quiz asks a question whose answers are in another order each time. right is
// the first of them.
func (a *asker) quiz(question string, answers ...string) error {
	order := rand.Perm(len(answers))
	fmt.Fprintf(a.out, "\n%s\n\n", question)
	for i, k := range order {
		fmt.Fprintf(a.out, "  %d  %s\n", i+1, answers[k])
	}
	fmt.Fprint(a.out, "\nNumber of the right answer: ")
	got, err := a.line()
	if err != nil {
		return err
	}
	for i, k := range order {
		if got == fmt.Sprint(i+1) && k == 0 {
			return nil
		}
	}
	return errors.New("that's not right. Read the text above again before you try once more. Nothing was changed")
}

// yes wants the whole word.
func (a *asker) yes(question string) bool {
	fmt.Fprintf(a.out, "\n%s\nType yes or no: ", question)
	s, err := a.line()
	return err == nil && strings.EqualFold(s, "yes")
}

const warning = `
==================== STOP AND READ THIS ====================

You are about to replace part of the system on this headset.

 * It can go wrong. The headset may never start again, and
   everything on it may be lost.
 * Nobody will fix it for you or pay for it. Don't count on
   the warranty.
 * This is experimental. Very few headsets have done it.
 * Afterwards never install a system update from Meta, never
   lock the bootloader and don't factory reset it.
 * It takes about 10 minutes. If the cable comes out while it
   writes, the headset may not start.

Is it really YOUR headset? If a parent or anybody else bought
it, stop now and get them. They have to read this and decide,
not you.

============================================================`

func (a *asker) flash(serial, build string, battery int) error {
	if err := a.typed(warning, "this is my headset and I can lose it", 15*time.Second); err != nil {
		return err
	}
	if err := a.quiz("What can happen to the headset?", "It may never start again", "Nothing, this only installs an app", "Meta repairs it for free if it breaks"); err != nil {
		return err
	}
	if err := a.quiz("What must you not do while it is writing?", "Unplug the cable", "Look at the screen", "Leave the room"); err != nil {
		return err
	}
	return a.typed(fmt.Sprintf(`This is what will happen:

  Headset     Quest 3, serial number %s
  Build       %s (read from the headset, and the images match it)
  Battery     %d %%
  Replaced    product and system_ext
  Way back    noculus-patcher restore`, serial, build, battery), "FLASH "+last4(serial), 5*time.Second)
}

func (a *asker) restore(serial, build string) error {
	return a.typed(fmt.Sprintf(`This puts the stock system of build %s back on the headset with
serial number %s. Don't unplug it while it writes.`, build, serial), "RESTORE "+last4(serial), 3*time.Second)
}

func last4(s string) string { return s[max(0, len(s)-4):] }
