package migrate

import (
	"fmt"
	"strings"
	"unicode"
)

// Split divides a SQL script into statements.
// It understands line comments, block comments, standard string literals,
// and dollar quotes. Migrations must not use PostgreSQL escape-string syntax.
func Split(sql string) ([]string, error) {
	sql = strings.ReplaceAll(sql, "\r\n", "\n")
	sql = strings.ReplaceAll(sql, "\r", "\n")

	var stmts []string
	var b strings.Builder
	code := false
	flush := func() {
		if code {
			stmts = append(stmts, strings.TrimSpace(b.String()))
		}
		b.Reset()
		code = false
	}

	i := 0
	n := len(sql)
	for i < n {
		switch {
		case sql[i] == '-' && i+1 < n && sql[i+1] == '-':
			b.WriteString("--")
			i += 2
			for i < n && sql[i] != '\n' {
				b.WriteByte(sql[i])
				i++
			}
		case sql[i] == '/' && i+1 < n && sql[i+1] == '*':
			end := strings.Index(sql[i+2:], "*/")
			if end < 0 {
				return nil, fmt.Errorf("unterminated block comment")
			}
			end = i + 2 + end + 2
			b.WriteString(sql[i:end])
			i = end
		case sql[i] == '\'':
			b.WriteByte('\'')
			i++
			closed := false
			for i < n {
				b.WriteByte(sql[i])
				if sql[i] == '\'' {
					i++
					if i < n && sql[i] == '\'' {
						b.WriteByte(sql[i])
						i++
						continue
					}
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, fmt.Errorf("unterminated string literal")
			}
			code = true
		case sql[i] == '$':
			tag, ok := dollarTag(sql[i:])
			if !ok {
				b.WriteByte('$')
				if !unicode.IsSpace(rune(sql[i])) {
					code = true
				}
				i++
				continue
			}
			rest := sql[i+len(tag):]
			rel := strings.Index(rest, tag)
			if rel < 0 {
				return nil, fmt.Errorf("unterminated dollar quote %s", tag)
			}
			end := i + len(tag) + rel + len(tag)
			b.WriteString(sql[i:end])
			i = end
			code = true
		case sql[i] == ';':
			flush()
			i++
		default:
			if !unicode.IsSpace(rune(sql[i])) {
				code = true
			}
			b.WriteByte(sql[i])
			i++
		}
	}
	flush()
	return stmts, nil
}

func dollarTag(s string) (string, bool) {
	if len(s) < 2 || s[0] != '$' {
		return "", false
	}
	for i := 1; i < len(s); i++ {
		if s[i] == '$' {
			return s[:i+1], true
		}
		if !dollarIdent(s[i], i == 1) {
			return "", false
		}
	}
	return "", false
}

func dollarIdent(c byte, first bool) bool {
	if c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c >= 0x80 {
		return true
	}
	if first {
		return false
	}
	return c >= '0' && c <= '9'
}

func validateStatement(stmt string) error {
	kw, err := firstKeyword(stmt)
	if err != nil {
		return err
	}
	switch kw {
	case "BEGIN", "COMMIT", "ROLLBACK", "ABORT", "VACUUM", "SAVEPOINT", "START", "END", "RELEASE":
		return fmt.Errorf("statement starts with %s, which the migration runner does not allow", kw)
	}
	if strings.Contains(strings.ToUpper(stmt), "CONCURRENTLY") {
		return fmt.Errorf("CONCURRENTLY cannot run inside a transactional migration")
	}
	return nil
}

func firstKeyword(stmt string) (string, error) {
	s := stmt
	i := 0
	for i < len(s) {
		switch {
		case s[i] == ' ' || s[i] == '\n' || s[i] == '\t' || s[i] == '\r' || s[i] == '\f':
			i++
		case strings.HasPrefix(s[i:], "--"):
			i += 2
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case strings.HasPrefix(s[i:], "/*"):
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return "", fmt.Errorf("unterminated block comment")
			}
			i += 2 + end + 2
		default:
			j := i
			for j < len(s) {
				c := s[j]
				if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_' {
					j++
					continue
				}
				break
			}
			return strings.ToUpper(s[i:j]), nil
		}
	}
	return "", nil
}
