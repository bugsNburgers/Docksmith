package parser

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// InstructionType identifies a parsed Docksmithfile instruction.
type InstructionType string

const (
	InstructionFrom    InstructionType = "FROM"
	InstructionCopy    InstructionType = "COPY"
	InstructionRun     InstructionType = "RUN"
	InstructionWorkdir InstructionType = "WORKDIR"
	InstructionEnv     InstructionType = "ENV"
	InstructionCmd     InstructionType = "CMD"
)

// Instruction is a parsed line in the Docksmithfile AST.
type Instruction struct {
	Type InstructionType
	Args []string
	Raw  string
	Line int
}

// ParseFile reads and parses a Docksmithfile from disk.
func ParseFile(path string) ([]Instruction, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read Docksmithfile %q: %w", path, err)
	}
	return Parse(string(data))
}

// Parse converts Docksmithfile text into a strict instruction AST.
func Parse(content string) ([]Instruction, error) {
	var instructions []Instruction

	scanner := bufio.NewScanner(strings.NewReader(content))
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 1024*1024)

	lineNo := 0
	for scanner.Scan() {
		lineNo++
		raw := scanner.Text()
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}

		inst, err := parseLine(trimmed, raw, lineNo)
		if err != nil {
			return nil, err
		}
		instructions = append(instructions, inst)
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan Docksmithfile: %w", err)
	}

	return instructions, nil
}

func parseLine(trimmed string, raw string, lineNo int) (Instruction, error) {
	op, rest, ok := splitOpAndRest(trimmed)
	if !ok {
		return Instruction{}, fmt.Errorf("line %d: missing instruction", lineNo)
	}

	switch InstructionType(op) {
	case InstructionFrom:
		arg := strings.TrimSpace(rest)
		if err := validateFromArg(arg); err != nil {
			return Instruction{}, fmt.Errorf("line %d: %w", lineNo, err)
		}
		return Instruction{Type: InstructionFrom, Args: []string{arg}, Raw: raw, Line: lineNo}, nil
	case InstructionCopy:
		fields := strings.Fields(rest)
		if len(fields) != 2 {
			return Instruction{}, fmt.Errorf("line %d: COPY requires exactly 2 arguments: src dest", lineNo)
		}
		return Instruction{Type: InstructionCopy, Args: []string{fields[0], fields[1]}, Raw: raw, Line: lineNo}, nil
	case InstructionRun:
		cmd := strings.TrimSpace(rest)
		if cmd == "" {
			return Instruction{}, fmt.Errorf("line %d: RUN requires a command", lineNo)
		}
		return Instruction{Type: InstructionRun, Args: []string{cmd}, Raw: raw, Line: lineNo}, nil
	case InstructionWorkdir:
		path := strings.TrimSpace(rest)
		if path == "" {
			return Instruction{}, fmt.Errorf("line %d: WORKDIR requires a path", lineNo)
		}
		if len(strings.Fields(path)) != 1 {
			return Instruction{}, fmt.Errorf("line %d: WORKDIR requires exactly 1 argument", lineNo)
		}
		return Instruction{Type: InstructionWorkdir, Args: []string{path}, Raw: raw, Line: lineNo}, nil
	case InstructionEnv:
		entry := strings.TrimSpace(rest)
		if err := validateEnvArg(entry); err != nil {
			return Instruction{}, fmt.Errorf("line %d: %w", lineNo, err)
		}
		return Instruction{Type: InstructionEnv, Args: []string{entry}, Raw: raw, Line: lineNo}, nil
	case InstructionCmd:
		cmdRaw := strings.TrimSpace(rest)
		args, err := parseCmdArray(cmdRaw)
		if err != nil {
			return Instruction{}, fmt.Errorf("line %d: %w", lineNo, err)
		}
		return Instruction{Type: InstructionCmd, Args: args, Raw: raw, Line: lineNo}, nil
	default:
		return Instruction{}, fmt.Errorf("line %d: unknown instruction %q", lineNo, op)
	}
}

func splitOpAndRest(line string) (string, string, bool) {
	line = strings.TrimSpace(line)
	if line == "" {
		return "", "", false
	}
	parts := strings.SplitN(line, " ", 2)
	if len(parts) == 1 {
		return parts[0], "", true
	}
	return parts[0], parts[1], true
}

func validateFromArg(arg string) error {
	if arg == "" {
		return fmt.Errorf("FROM requires image[:tag]")
	}
	if len(strings.Fields(arg)) != 1 {
		return fmt.Errorf("FROM requires exactly one image reference")
	}
	if strings.Count(arg, ":") > 1 {
		return fmt.Errorf("invalid FROM image reference %q", arg)
	}
	name, tag, hasTag := strings.Cut(arg, ":")
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("invalid FROM image reference %q: name is empty", arg)
	}
	if hasTag && strings.TrimSpace(tag) == "" {
		return fmt.Errorf("invalid FROM image reference %q: tag is empty", arg)
	}
	return nil
}

func validateEnvArg(entry string) error {
	if entry == "" {
		return fmt.Errorf("ENV requires key=value")
	}
	if len(strings.Fields(entry)) != 1 {
		return fmt.Errorf("ENV requires a single key=value argument")
	}
	parts := strings.SplitN(entry, "=", 2)
	if len(parts) != 2 {
		return fmt.Errorf("ENV requires key=value")
	}
	key := strings.TrimSpace(parts[0])
	if key == "" {
		return fmt.Errorf("ENV key is empty")
	}
	return nil
}

func parseCmdArray(cmdRaw string) ([]string, error) {
	if cmdRaw == "" {
		return nil, fmt.Errorf("CMD requires a JSON array of strings")
	}
	var args []string
	if err := json.Unmarshal([]byte(cmdRaw), &args); err != nil {
		return nil, fmt.Errorf("CMD must be a valid JSON array of strings: %w", err)
	}
	if args == nil {
		return nil, fmt.Errorf("CMD must be a valid JSON array of strings")
	}
	return args, nil
}
