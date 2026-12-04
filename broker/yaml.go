package main

// A small YAML reader for the tenant file, standard library only. It reads the subset a configuration
// file needs and refuses everything else with a line number:
//   - block mappings (`key: value`, `key:` followed by an indented block) and block sequences (`- item`,
//     `- key: value` with further keys of the item indented below it), a sequence may sit at its key's indent;
//   - flow mappings and sequences (`{a: 1, b: [x, y]}`), also spread over several lines;
//   - scalars: plain, "double-quoted" (escapes \" \\ \/ \n \t \r \uXXXX), 'single-quoted' ('' is a quote); null, ~ and an
//     empty value are null; true/false; integers and decimals; everything else is text;
//   - comments (`#` at the line start or after a blank), a leading `---`.
// Not read (an error): anchors, aliases, tags, block scalars (| and >), multi-document files, tabs as indentation.
// The result is made of map[string]any, []any, string, int64, float64, bool and nil, ready for a JSON round trip into
// the typed structs (tenants.go), which then refuses unknown keys.

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

type yamlLine struct {
	indent int
	text   string
	number int
}

// parseYAML reads one document.
func parseYAML(content []byte) (any, error) {
	lines, err := splitYAMLLines(string(content))
	if err != nil {
		return nil, err
	}
	if len(lines) == 0 {
		return nil, nil
	}
	parser := &yamlParser{lines: lines}
	value, err := parser.parseBlock(lines[0].indent)
	if err != nil {
		return nil, err
	}
	if parser.position < len(parser.lines) {
		line := parser.lines[parser.position]
		return nil, fmt.Errorf("yaml line %d: unexpected indentation", line.number)
	}
	return value, nil
}

func splitYAMLLines(content string) ([]yamlLine, error) {
	var lines []yamlLine
	for index, raw := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		number := index + 1
		trimmedLeft := strings.TrimLeft(raw, " ")
		if strings.HasPrefix(trimmedLeft, "\t") {
			return nil, fmt.Errorf("yaml line %d: tabs are not allowed as indentation", number)
		}
		text := strings.TrimRight(stripYAMLComment(trimmedLeft), " \t")
		if text == "" {
			continue
		}
		if text == "---" && len(lines) == 0 {
			continue
		}
		if text == "---" || text == "..." {
			return nil, fmt.Errorf("yaml line %d: only one document is read", number)
		}
		lines = append(lines, yamlLine{indent: len(raw) - len(trimmedLeft), text: text, number: number})
	}
	return lines, nil
}

// stripYAMLComment cuts a comment that starts outside quotes at the line start or after a blank.
func stripYAMLComment(text string) string {
	inSingle, inDouble := false, false
	for index := 0; index < len(text); index++ {
		character := text[index]
		switch {
		case inDouble:
			if character == '\\' {
				index++
			} else if character == '"' {
				inDouble = false
			}
		case inSingle:
			if character == '\'' {
				inSingle = false
			}
		case character == '"':
			inDouble = true
		case character == '\'':
			inSingle = true
		case character == '#' && (index == 0 || text[index-1] == ' ' || text[index-1] == '\t'):
			return text[:index]
		}
	}
	return text
}

type yamlParser struct {
	lines    []yamlLine
	position int
}

func isSequenceItem(text string) bool {
	return text == "-" || strings.HasPrefix(text, "- ")
}

func (parser *yamlParser) parseBlock(indent int) (any, error) {
	if parser.position >= len(parser.lines) {
		return nil, nil
	}
	if isSequenceItem(parser.lines[parser.position].text) {
		return parser.parseSequence(indent)
	}
	return parser.parseMapping(indent)
}

func (parser *yamlParser) parseMapping(indent int) (any, error) {
	result := map[string]any{}
	for parser.position < len(parser.lines) {
		line := parser.lines[parser.position]
		if line.indent < indent {
			break
		}
		if line.indent > indent {
			return nil, fmt.Errorf("yaml line %d: unexpected indentation", line.number)
		}
		if isSequenceItem(line.text) {
			break
		}
		key, rest, ok := splitMappingEntry(line.text)
		if !ok {
			return nil, fmt.Errorf("yaml line %d: expected `key: value`", line.number)
		}
		name, err := parseYAMLKey(key, line.number)
		if err != nil {
			return nil, err
		}
		if _, duplicate := result[name]; duplicate {
			return nil, fmt.Errorf("yaml line %d: duplicate key %q", line.number, name)
		}
		parser.position++
		if rest == "" {
			value, err := parser.parseNested(indent, true)
			if err != nil {
				return nil, err
			}
			result[name] = value
			continue
		}
		value, err := parser.parseInlineValue(rest, line.number)
		if err != nil {
			return nil, err
		}
		result[name] = value
	}
	return result, nil
}

// parseNested reads the block below a `key:` or `-` line: deeper indented lines, or (for a key) a sequence at the
// key's own indent.
func (parser *yamlParser) parseNested(indent int, allowSameIndentSequence bool) (any, error) {
	if parser.position >= len(parser.lines) {
		return nil, nil
	}
	next := parser.lines[parser.position]
	if next.indent > indent {
		return parser.parseBlock(next.indent)
	}
	if allowSameIndentSequence && next.indent == indent && isSequenceItem(next.text) {
		return parser.parseSequence(indent)
	}
	return nil, nil
}

func (parser *yamlParser) parseSequence(indent int) (any, error) {
	result := []any{}
	for parser.position < len(parser.lines) {
		line := parser.lines[parser.position]
		if line.indent != indent || !isSequenceItem(line.text) {
			if line.indent > indent {
				return nil, fmt.Errorf("yaml line %d: unexpected indentation", line.number)
			}
			break
		}
		content := strings.TrimLeft(strings.TrimPrefix(line.text, "-"), " ")
		if content == "" {
			parser.position++
			value, err := parser.parseNested(indent, false)
			if err != nil {
				return nil, err
			}
			result = append(result, value)
			continue
		}
		contentIndent := indent + len(line.text) - len(content)
		if isSequenceItem(content) || isBlockMappingEntry(content) {
			// the item is a block of its own that starts on this line: re-read the rest of the line at its column
			parser.lines[parser.position] = yamlLine{indent: contentIndent, text: content, number: line.number}
			value, err := parser.parseBlock(contentIndent)
			if err != nil {
				return nil, err
			}
			result = append(result, value)
			continue
		}
		parser.position++
		value, err := parser.parseInlineValue(content, line.number)
		if err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, nil
}

// isBlockMappingEntry tells whether text starts a block mapping (`key: …` or `key:`), as opposed to a scalar or a flow
// collection.
func isBlockMappingEntry(text string) bool {
	if strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") {
		return false
	}
	_, _, ok := splitMappingEntry(text)
	return ok
}

// splitMappingEntry finds the first `: ` (or a trailing `:`) outside quotes and flow brackets.
func splitMappingEntry(text string) (string, string, bool) {
	inSingle, inDouble, depth := false, false, 0
	for index := 0; index < len(text); index++ {
		character := text[index]
		switch {
		case inDouble:
			if character == '\\' {
				index++
			} else if character == '"' {
				inDouble = false
			}
		case inSingle:
			if character == '\'' {
				inSingle = false
			}
		case character == '"':
			inDouble = true
		case character == '\'':
			inSingle = true
		case character == '{' || character == '[':
			depth++
		case character == '}' || character == ']':
			depth--
		case character == ':' && depth == 0:
			if index == len(text)-1 {
				return strings.TrimSpace(text[:index]), "", index > 0
			}
			if text[index+1] == ' ' {
				return strings.TrimSpace(text[:index]), strings.TrimSpace(text[index+1:]), index > 0
			}
		}
	}
	return "", "", false
}

func parseYAMLKey(key string, number int) (string, error) {
	if key == "" {
		return "", fmt.Errorf("yaml line %d: empty key", number)
	}
	if key[0] == '"' || key[0] == '\'' {
		value, rest, err := parseQuoted(key)
		if err != nil || strings.TrimSpace(rest) != "" {
			return "", fmt.Errorf("yaml line %d: invalid quoted key", number)
		}
		return value, nil
	}
	if strings.ContainsAny(key[:1], "&*!|>%@`") {
		return "", fmt.Errorf("yaml line %d: anchors, aliases, tags and block scalars are not supported", number)
	}
	return key, nil
}

// parseInlineValue reads a scalar or a flow collection; a flow collection may continue on the following lines.
func (parser *yamlParser) parseInlineValue(text string, number int) (any, error) {
	if text[0] == '{' || text[0] == '[' {
		for !flowBalanced(text) {
			if parser.position >= len(parser.lines) {
				return nil, fmt.Errorf("yaml line %d: unclosed flow collection", number)
			}
			text += " " + parser.lines[parser.position].text
			parser.position++
		}
		scanner := &flowScanner{text: text, number: number}
		value, err := scanner.parseValue()
		if err != nil {
			return nil, err
		}
		scanner.skipSpace()
		if scanner.position != len(scanner.text) {
			return nil, fmt.Errorf("yaml line %d: unexpected text after a flow collection", number)
		}
		return value, nil
	}
	switch text[0] {
	case '&', '*', '!', '|', '>', '%', '@', '`':
		return nil, fmt.Errorf("yaml line %d: anchors, aliases, tags and block scalars are not supported", number)
	case '"', '\'':
		value, rest, err := parseQuoted(text)
		if err != nil {
			return nil, fmt.Errorf("yaml line %d: %v", number, err)
		}
		if strings.TrimSpace(rest) != "" {
			return nil, fmt.Errorf("yaml line %d: unexpected text after a quoted value", number)
		}
		return value, nil
	}
	return resolvePlainScalar(text), nil
}

func flowBalanced(text string) bool {
	inSingle, inDouble, depth := false, false, 0
	for index := 0; index < len(text); index++ {
		character := text[index]
		switch {
		case inDouble:
			if character == '\\' {
				index++
			} else if character == '"' {
				inDouble = false
			}
		case inSingle:
			if character == '\'' {
				inSingle = false
			}
		case character == '"':
			inDouble = true
		case character == '\'':
			inSingle = true
		case character == '{' || character == '[':
			depth++
		case character == '}' || character == ']':
			depth--
		}
	}
	return depth <= 0 && !inSingle && !inDouble
}

// parseQuoted reads a quoted scalar at the start of text and answers the rest after the closing quote.
func parseQuoted(text string) (string, string, error) {
	quote := text[0]
	var builder strings.Builder
	for index := 1; index < len(text); index++ {
		character := text[index]
		if quote == '\'' {
			if character == '\'' {
				if index+1 < len(text) && text[index+1] == '\'' {
					builder.WriteByte('\'')
					index++
					continue
				}
				return builder.String(), text[index+1:], nil
			}
			builder.WriteByte(character)
			continue
		}
		switch character {
		case '"':
			return builder.String(), text[index+1:], nil
		case '\\':
			if index+1 >= len(text) {
				return "", "", fmt.Errorf("unfinished escape")
			}
			index++
			switch text[index] {
			case '"', '\\', '/':
				builder.WriteByte(text[index])
			case 'n':
				builder.WriteByte('\n')
			case 't':
				builder.WriteByte('\t')
			case 'r':
				builder.WriteByte('\r')
			case '0':
				builder.WriteByte(0)
			case 'u':
				if index+4 >= len(text) {
					return "", "", fmt.Errorf("invalid \\u escape")
				}
				code, err := strconv.ParseUint(text[index+1:index+5], 16, 32)
				if err != nil {
					return "", "", fmt.Errorf("invalid \\u escape")
				}
				builder.WriteRune(rune(code))
				index += 4
			default:
				return "", "", fmt.Errorf("unsupported escape \\%c", text[index])
			}
		default:
			builder.WriteByte(character)
		}
	}
	return "", "", fmt.Errorf("unclosed quote")
}

func resolvePlainScalar(text string) any {
	switch text {
	case "", "~", "null", "Null", "NULL":
		return nil
	case "true", "True", "TRUE":
		return true
	case "false", "False", "FALSE":
		return false
	}
	if integer, err := strconv.ParseInt(strings.ReplaceAll(text, "_", ""), 10, 64); err == nil && !strings.HasPrefix(text, "_") {
		return integer
	}
	if strings.ContainsAny(text, ".eE") {
		if decimal, err := strconv.ParseFloat(text, 64); err == nil {
			return decimal
		}
	}
	return text
}

type flowScanner struct {
	text     string
	position int
	number   int
}

func (scanner *flowScanner) skipSpace() {
	for scanner.position < len(scanner.text) && (scanner.text[scanner.position] == ' ' || scanner.text[scanner.position] == '\t') {
		scanner.position++
	}
}

func (scanner *flowScanner) fail(message string) error {
	return fmt.Errorf("yaml line %d: %s", scanner.number, message)
}

func (scanner *flowScanner) parseValue() (any, error) {
	scanner.skipSpace()
	if scanner.position >= len(scanner.text) {
		return nil, scanner.fail("value expected")
	}
	switch scanner.text[scanner.position] {
	case '{':
		return scanner.parseMap()
	case '[':
		return scanner.parseList()
	case '"', '\'':
		value, rest, err := parseQuoted(scanner.text[scanner.position:])
		if err != nil {
			return nil, scanner.fail(err.Error())
		}
		scanner.position = len(scanner.text) - len(rest)
		return value, nil
	case '&', '*', '!', '|', '>':
		return nil, scanner.fail("anchors, aliases, tags and block scalars are not supported")
	}
	start := scanner.position
	for scanner.position < len(scanner.text) && !strings.ContainsRune(",]}", rune(scanner.text[scanner.position])) {
		scanner.position++
	}
	return resolvePlainScalar(strings.TrimSpace(scanner.text[start:scanner.position])), nil
}

func (scanner *flowScanner) parseKey() (string, error) {
	scanner.skipSpace()
	if scanner.position < len(scanner.text) && (scanner.text[scanner.position] == '"' || scanner.text[scanner.position] == '\'') {
		value, rest, err := parseQuoted(scanner.text[scanner.position:])
		if err != nil {
			return "", scanner.fail(err.Error())
		}
		scanner.position = len(scanner.text) - len(rest)
		return value, nil
	}
	start := scanner.position
	for scanner.position < len(scanner.text) {
		character := scanner.text[scanner.position]
		if character == ':' || character == ',' || character == '}' {
			break
		}
		scanner.position++
	}
	key := strings.TrimSpace(scanner.text[start:scanner.position])
	if key == "" || !utf8.ValidString(key) {
		return "", scanner.fail("empty key in a flow mapping")
	}
	return key, nil
}

func (scanner *flowScanner) parseMap() (any, error) {
	scanner.position++
	result := map[string]any{}
	for {
		scanner.skipSpace()
		if scanner.position >= len(scanner.text) {
			return nil, scanner.fail("unclosed {")
		}
		if scanner.text[scanner.position] == '}' {
			scanner.position++
			return result, nil
		}
		key, err := scanner.parseKey()
		if err != nil {
			return nil, err
		}
		scanner.skipSpace()
		if scanner.position >= len(scanner.text) || scanner.text[scanner.position] != ':' {
			return nil, scanner.fail("expected : after " + strconv.Quote(key))
		}
		scanner.position++
		value, err := scanner.parseValue()
		if err != nil {
			return nil, err
		}
		if _, duplicate := result[key]; duplicate {
			return nil, scanner.fail("duplicate key " + strconv.Quote(key))
		}
		result[key] = value
		scanner.skipSpace()
		if scanner.position < len(scanner.text) && scanner.text[scanner.position] == ',' {
			scanner.position++
			continue
		}
		if scanner.position < len(scanner.text) && scanner.text[scanner.position] == '}' {
			continue
		}
		return nil, scanner.fail("expected , or } in a flow mapping")
	}
}

func (scanner *flowScanner) parseList() (any, error) {
	scanner.position++
	result := []any{}
	for {
		scanner.skipSpace()
		if scanner.position >= len(scanner.text) {
			return nil, scanner.fail("unclosed [")
		}
		if scanner.text[scanner.position] == ']' {
			scanner.position++
			return result, nil
		}
		value, err := scanner.parseValue()
		if err != nil {
			return nil, err
		}
		result = append(result, value)
		scanner.skipSpace()
		if scanner.position < len(scanner.text) && scanner.text[scanner.position] == ',' {
			scanner.position++
			continue
		}
		if scanner.position < len(scanner.text) && scanner.text[scanner.position] == ']' {
			continue
		}
		return nil, scanner.fail("expected , or ] in a flow sequence")
	}
}
