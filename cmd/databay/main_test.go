package main

import (
	"flag"
	"testing"
)

func TestParseInterspersed(t *testing.T) {
	fs := flag.NewFlagSet("push", flag.ContinueOnError)
	source := fs.String("source", "", "")
	jsonOut := fs.Bool("json", false, "")
	var tags multiFlag
	fs.Var(&tags, "tag", "")

	args := []string{"/tmp/dir", "--source", "field", "--tag", "a", "--json", "--tag=b"}
	if err := parseInterspersed(fs, args); err != nil {
		t.Fatalf("parseInterspersed: %v", err)
	}
	if fs.NArg() != 1 || fs.Arg(0) != "/tmp/dir" {
		t.Fatalf("unexpected positional args: %v", fs.Args())
	}
	if *source != "field" || !*jsonOut || len(tags) != 2 || tags[0] != "a" || tags[1] != "b" {
		t.Fatalf("unexpected parsed flags: source=%q json=%v tags=%v", *source, *jsonOut, tags)
	}
}
