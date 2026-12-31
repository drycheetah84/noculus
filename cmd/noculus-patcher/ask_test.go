package main

import (
	"bufio"
	"io"
	"regexp"
	"strings"
	"testing"
	"time"
)

// person answers with the given lines and takes pace for each of them. The
// word QUIZ stands for the right number of a question.
type person struct {
	clock time.Time
	pace  time.Duration
	lines []string
	seen  strings.Builder
}

func (p *person) Write(b []byte) (int, error) { return p.seen.Write(b) }

func (p *person) Read(b []byte) (int, error) {
	if len(p.lines) == 0 {
		return 0, io.EOF
	}
	l := p.lines[0]
	p.lines = p.lines[1:]
	p.clock = p.clock.Add(p.pace)
	if right, ok := strings.CutPrefix(l, "QUIZ "); ok {
		all := regexp.MustCompile(`(\d)  `+right).FindAllStringSubmatch(p.seen.String(), -1)
		l = all[len(all)-1][1]
	}
	return copy(b, l+"\n"), nil
}

func ask(pace time.Duration, lines ...string) (error, string) {
	p := &person{clock: time.Unix(0, 0), pace: pace, lines: lines}
	a := &asker{bufio.NewReaderSize(p, 256), p, func() time.Time { return p.clock }}
	return a.flash("2G0YABCD1234", "53145330037100520", 80), p.seen.String()
}

func TestQuestions(t *testing.T) {
	const mine, never, cable, flash = "this is my headset and I can lose it", "QUIZ It may never start again", "QUIZ Unplug the cable", "FLASH 1234"
	slow := 20 * time.Second
	if err, _ := ask(slow, mine, never, cable, flash); err != nil {
		t.Fatal("an adult who reads:", err)
	}
	for name, lines := range map[string][]string{
		"nothing":        {},
		"only Enter":     {"", "", "", ""},
		"y":              {"y", "y", "y", "y"},
		"yes":            {"yes", "yes", "yes", "yes"},
		"shouting":       {strings.ToUpper(mine), never, cable, flash},
		"wrong answer":   {mine, "QUIZ Nothing, this only installs an app", cable, flash},
		"wrong answer 2": {mine, never, "QUIZ Look at the screen", flash},
		"no number":      {mine, never, cable, "FLASH"},
		"other headset":  {mine, never, cable, "FLASH 9999"},
		"gave up":        {mine, never, cable},
	} {
		if err, _ := ask(slow, lines...); err == nil {
			t.Errorf("%s: went on", name)
		}
	}
	err, seen := ask(time.Second, mine, mine, mine, mine, never, cable, flash)
	if err == nil || strings.Count(seen, "Nobody reads that fast") != 3 {
		t.Error("somebody who doesn't read got through:", err)
	}
}
