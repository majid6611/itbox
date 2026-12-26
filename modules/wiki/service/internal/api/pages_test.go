package api

import "testing"

func TestPrefixQuery(t *testing.T) {
	cases := map[string]string{
		"onboard":       "onboard:*",
		"onboard guide": "onboard:* & guide:*",
		"  a'b | c&d  ": "a:* & b:* & c:* & d:*",
		"qa-routine":    "qa:* & routine:*",
		"guides/qa-1":   "guides:* & qa:* & 1:*",
		"!!! ???":       "",
		"":              "",
		"راهنما شرکت":   "راهنما:* & شرکت:*",
		"x:* | y":       "x:* & y:*",
	}
	for in, want := range cases {
		if got := prefixQuery(in); got != want {
			t.Errorf("prefixQuery(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanSnippet(t *testing.T) {
	got := cleanSnippet("a &amp; <<b>>\n  c")
	if got != "a & <<b>> c" {
		t.Errorf("got %q", got)
	}
}

func TestRuleAllows(t *testing.T) {
	if !ruleAllows(nil, []string{"any"}, true) {
		t.Error("a page with no rules is open to everyone")
	}
	rules := []WikiPermissionRule{{Group: "hr", Access: "write"}, {Group: "dev", Access: "read"}}
	if !ruleAllows(rules, []string{"hr"}, true) || !ruleAllows(rules, []string{"hr"}, false) {
		t.Error("write grants write and read")
	}
	if !ruleAllows(rules, []string{"dev"}, false) || ruleAllows(rules, []string{"dev"}, true) {
		t.Error("read grants read only")
	}
	if ruleAllows(rules, []string{"sales"}, false) || ruleAllows(rules, []string{""}, false) {
		t.Error("an unlisted group (or none) is shut out")
	}
	// Any of a person's groups is enough, and the best right wins.
	if !ruleAllows(rules, []string{"dev", "hr"}, true) || ruleAllows(rules, []string{"sales", "dev"}, true) {
		t.Error("rights must come from every group the person is in")
	}
}
