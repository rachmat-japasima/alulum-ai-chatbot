package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestCLIRejectsInvalidArgumentsBeforeDatabase(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	var stdout, stderr bytes.Buffer
	cases := [][]string{
		{},
		{"unknown"},
		{"list", "extra"},
		{"inspect"},
		{"inspect", "--queue", "inbound"},
		{"inspect", "--queue", "inbound", "--id", "not-a-uuid"},
		{"inspect", "--queue", "inbound", "--id", "00000000-0000-0000-0000-000000000000"},
		{"requeue", "--queue", "inbound", "--id", "11111111-1111-4111-8111-111111111111"},
		{"requeue", "--queue", "inbound", "--id", "11111111-1111-4111-8111-111111111111", "--actor", "op"},
		{"requeue", "--queue", "inbound", "--id", "11111111-1111-4111-8111-111111111111", "--reason", "why"},
		{"requeue", "--queue", "inbound", "--id", "11111111-1111-4111-8111-111111111111", "--actor", "op", "--reason", "why"},
		{"list", "--limit", "0"},
		{"list", "--limit", "-1"},
		{"list", "--limit", "201"},
		{"list", "--bad-flag"},
	}
	for _, args := range cases {
		stdout.Reset()
		stderr.Reset()
		if err := run(args, &stdout, &stderr); err == nil {
			t.Fatalf("args %v accepted", args)
		}
		if stdout.Len() != 0 {
			t.Fatalf("args %v wrote stdout %q", args, stdout.String())
		}
	}
}

func TestCLIRequiresDatabaseURLForValidCommand(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	var stdout, stderr bytes.Buffer
	err := run([]string{"list"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL is required") {
		t.Fatalf("err = %v", err)
	}
}

func TestCLIRejectsOutOfRangeLimitWithClearError(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	for _, value := range []string{"0", "-1", "201"} {
		var stdout, stderr bytes.Buffer
		err := run([]string{"list", "--limit", value}, &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), "--limit must be between 1 and 200") {
			t.Fatalf("limit %s err = %v", value, err)
		}
		if stdout.Len() != 0 {
			t.Fatalf("limit %s wrote stdout %q", value, stdout.String())
		}
	}
}
