package parser

import (
	"strings"
	"testing"
)

func TestParseValidDocksmithfile(t *testing.T) {
	content := strings.Join([]string{
		"FROM base-image:latest",
		"COPY app /app",
		"RUN echo hello world",
		"  WORKDIR /app  ",
		"ENV APP_ENV=prod",
		"CMD [\"/bin/sh\",\"-c\",\"echo done\"]",
	}, "\n")

	got, err := Parse(content)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	if len(got) != 6 {
		t.Fatalf("Parse() instruction count = %d, want 6", len(got))
	}

	if got[0].Type != InstructionFrom || len(got[0].Args) != 1 || got[0].Args[0] != "base-image:latest" || got[0].Line != 1 {
		t.Fatalf("unexpected FROM instruction: %+v", got[0])
	}
	if got[1].Type != InstructionCopy || len(got[1].Args) != 2 || got[1].Args[0] != "app" || got[1].Args[1] != "/app" || got[1].Line != 2 {
		t.Fatalf("unexpected COPY instruction: %+v", got[1])
	}
	if got[2].Type != InstructionRun || len(got[2].Args) != 1 || got[2].Args[0] != "echo hello world" || got[2].Line != 3 {
		t.Fatalf("unexpected RUN instruction: %+v", got[2])
	}
	if got[3].Type != InstructionWorkdir || len(got[3].Args) != 1 || got[3].Args[0] != "/app" || got[3].Line != 4 {
		t.Fatalf("unexpected WORKDIR instruction: %+v", got[3])
	}
	if got[4].Type != InstructionEnv || len(got[4].Args) != 1 || got[4].Args[0] != "APP_ENV=prod" || got[4].Line != 5 {
		t.Fatalf("unexpected ENV instruction: %+v", got[4])
	}
	if got[5].Type != InstructionCmd || got[5].Line != 6 {
		t.Fatalf("unexpected CMD instruction: %+v", got[5])
	}
	if len(got[5].Args) != 3 || got[5].Args[0] != "/bin/sh" || got[5].Args[1] != "-c" || got[5].Args[2] != "echo done" {
		t.Fatalf("unexpected CMD args: %+v", got[5].Args)
	}

	if got[3].Raw != "  WORKDIR /app  " {
		t.Fatalf("expected raw instruction to be preserved, got %q", got[3].Raw)
	}
}

func TestParseSkipsBlankLinesAndTracksLineNumbers(t *testing.T) {
	content := strings.Join([]string{
		"",
		"FROM base",
		"",
		"RUN echo hi",
	}, "\n")

	got, err := Parse(content)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("Parse() instruction count = %d, want 2", len(got))
	}
	if got[0].Line != 2 || got[1].Line != 4 {
		t.Fatalf("unexpected line numbers: %+v", got)
	}
}

func TestParseInvalidCases(t *testing.T) {
	tests := []struct {
		name    string
		content string
		wantErr string
	}{
		{
			name:    "unknown-instruction",
			content: "FRO base",
			wantErr: "line 1: unknown instruction",
		},
		{
			name:    "copy-arity",
			content: "COPY only-src",
			wantErr: "line 1: COPY requires exactly 2 arguments",
		},
		{
			name:    "run-empty",
			content: "RUN    ",
			wantErr: "line 1: RUN requires a command",
		},
		{
			name:    "workdir-empty",
			content: "WORKDIR",
			wantErr: "line 1: WORKDIR requires a path",
		},
		{
			name:    "env-invalid",
			content: "ENV INVALID",
			wantErr: "line 1: ENV requires key=value",
		},
		{
			name:    "cmd-not-json",
			content: "CMD not-json",
			wantErr: "line 1: CMD must be a valid JSON array of strings",
		},
		{
			name:    "cmd-not-string-array",
			content: "CMD [1,2]",
			wantErr: "line 1: CMD must be a valid JSON array of strings",
		},
		{
			name:    "from-empty-name",
			content: "FROM :latest",
			wantErr: "line 1: invalid FROM image reference",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.content)
			if err == nil {
				t.Fatalf("Parse() expected error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Parse() error = %q, want substring %q", err.Error(), tt.wantErr)
			}
		})
	}
}
