package ent

import (
	"strings"
	"unicode/utf8"
)

const maxSQLTemplateBytes = 4096

func sqlTemplate(query string) string {
	var builder strings.Builder
	builder.Grow(min(len(query), maxSQLTemplateBytes))
	spacePending := false
	truncated := false
	writeSpace := func() {
		if builder.Len() > 0 {
			spacePending = true
		}
	}
	writeToken := func(value string) {
		if spacePending && builder.Len() > 0 {
			builder.WriteByte(' ')
		}
		spacePending = false
		builder.WriteString(value)
	}
	writeByte := func(value byte) {
		if spacePending && builder.Len() > 0 {
			builder.WriteByte(' ')
		}
		spacePending = false
		builder.WriteByte(value)
	}

	for index := 0; index < len(query); {
		character := query[index]
		switch {
		case isSQLSpace(character):
			writeSpace()
			index++
		case character == '\'':
			writeToken("?")
			index = skipSQLString(query, index)
		case character == '"':
			end := skipSQLIdentifier(query, index)
			if end-index > maxSQLTemplateBytes {
				writeToken("?")
				truncated = true
				index = len(query)
				continue
			}
			writeToken(query[index:end])
			index = end
		case character == '$':
			if delimiter, bodyStart, ok := dollarQuoteStart(query, index); ok {
				writeToken("?")
				index = skipDollarQuote(query, delimiter, bodyStart)
			} else if index+1 < len(query) && isDigit(query[index+1]) {
				end := index + 2
				for end < len(query) && isDigit(query[end]) {
					end++
				}
				writeToken(query[index:end])
				index = end
			} else {
				writeByte(character)
				index++
			}
		case character == '-' && index+1 < len(query) && query[index+1] == '-':
			writeToken("--…")
			index = skipLineComment(query, index+2)
		case character == '/' && index+1 < len(query) && query[index+1] == '*':
			writeToken("/*…*/")
			index = skipBlockComment(query, index+2)
		case (character == '-' || character == '+') && startsSignedNumber(query, index):
			writeToken("?")
			index = skipNumber(query, index+1)
		case character == '.' && index+1 < len(query) && isDigit(query[index+1]) &&
			(index == 0 || !isSQLWord(query[index-1])):
			writeToken("?")
			index = skipNumber(query, index+1)
		case isDigit(character) && startsNumber(query, index):
			writeToken("?")
			index = skipNumber(query, index)
		default:
			writeByte(character)
			index++
		}
		if builder.Len() > maxSQLTemplateBytes {
			truncated = true
			break
		}
	}

	template := strings.TrimSpace(builder.String())
	if !truncated && len(template) <= maxSQLTemplateBytes {
		return template
	}
	const marker = " …[truncated]"
	limit := min(len(template), maxSQLTemplateBytes-len(marker))
	for limit > 0 && !utf8.ValidString(template[:limit]) {
		limit--
	}
	return strings.TrimSpace(template[:limit]) + marker
}

func skipSQLString(query string, start int) int {
	for index := start + 1; index < len(query); index++ {
		switch query[index] {
		case '\\':
			if index+1 < len(query) {
				index++
			}
		case '\'':
			if index+1 < len(query) && query[index+1] == '\'' {
				index++
				continue
			}
			return index + 1
		}
	}
	return len(query)
}

func skipSQLIdentifier(query string, start int) int {
	for index := start + 1; index < len(query); index++ {
		if query[index] != '"' {
			continue
		}
		if index+1 < len(query) && query[index+1] == '"' {
			index++
			continue
		}
		return index + 1
	}
	return len(query)
}

func dollarQuoteStart(query string, start int) (string, int, bool) {
	if start+1 >= len(query) {
		return "", 0, false
	}
	index := start + 1
	if query[index] != '$' {
		if !isDollarTagStart(query[index]) {
			return "", 0, false
		}
		index++
		for index < len(query) && isDollarTagCharacter(query[index]) {
			index++
		}
	}
	if index >= len(query) || query[index] != '$' {
		return "", 0, false
	}
	return query[start : index+1], index + 1, true
}

func skipDollarQuote(query, delimiter string, bodyStart int) int {
	if end := strings.Index(query[bodyStart:], delimiter); end >= 0 {
		return bodyStart + end + len(delimiter)
	}
	return len(query)
}

func skipLineComment(query string, start int) int {
	for start < len(query) && query[start] != '\n' && query[start] != '\r' {
		start++
	}
	return start
}

func skipBlockComment(query string, start int) int {
	depth := 1
	for index := start; index < len(query); index++ {
		if index+1 >= len(query) {
			break
		}
		switch query[index : index+2] {
		case "/*":
			depth++
			index++
		case "*/":
			depth--
			index++
			if depth == 0 {
				return index + 1
			}
		}
	}
	return len(query)
}

func startsSignedNumber(query string, index int) bool {
	if index+1 >= len(query) || !isDigit(query[index+1]) {
		return false
	}
	return index == 0 || !isSQLWord(query[index-1])
}

func startsNumber(query string, index int) bool {
	if !isDigit(query[index]) {
		return false
	}
	return index == 0 || (!isSQLWord(query[index-1]) && query[index-1] != '.')
}

func skipNumber(query string, index int) int {
	for index < len(query) && isDigit(query[index]) {
		index++
	}
	if index < len(query) && query[index] == '.' {
		index++
		for index < len(query) && isDigit(query[index]) {
			index++
		}
	}
	if index < len(query) && (query[index] == 'e' || query[index] == 'E') {
		exponent := index + 1
		if exponent < len(query) && (query[exponent] == '+' || query[exponent] == '-') {
			exponent++
		}
		digits := exponent
		for exponent < len(query) && isDigit(query[exponent]) {
			exponent++
		}
		if exponent > digits {
			index = exponent
		}
	}
	return index
}

func isSQLSpace(character byte) bool {
	return character == ' ' || character == '\t' || character == '\n' || character == '\r'
}

func isDigit(character byte) bool {
	return character >= '0' && character <= '9'
}

func isSQLWord(character byte) bool {
	return (character >= 'a' && character <= 'z') ||
		(character >= 'A' && character <= 'Z') ||
		isDigit(character) || character == '_' || character == '$'
}

func isDollarTagStart(character byte) bool {
	return (character >= 'a' && character <= 'z') ||
		(character >= 'A' && character <= 'Z') || character == '_'
}

func isDollarTagCharacter(character byte) bool {
	return isDollarTagStart(character) || isDigit(character)
}
