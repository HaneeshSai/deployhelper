package pgadmin

import "strings"

func isIdentByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// splitStatements splits a SQL script on semicolons that aren't inside
// quotes, comments or dollar-quoted bodies, so each statement can run on its
// own (as psql does) instead of as one implicit transaction.
func splitStatements(sql string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			out = append(out, s)
		}
		cur.Reset()
	}

	n := len(sql)
	for i := 0; i < n; {
		c := sql[i]
		switch {
		case c == '-' && i+1 < n && sql[i+1] == '-':
			j := i
			for j < n && sql[j] != '\n' {
				j++
			}
			cur.WriteString(sql[i:j])
			i = j

		case c == '/' && i+1 < n && sql[i+1] == '*':
			depth, j := 1, i+2
			for j < n && depth > 0 {
				switch {
				case sql[j] == '/' && j+1 < n && sql[j+1] == '*':
					depth++
					j += 2
				case sql[j] == '*' && j+1 < n && sql[j+1] == '/':
					depth--
					j += 2
				default:
					j++
				}
			}
			cur.WriteString(sql[i:min(j, n)])
			i = min(j, n)

		case c == '\'':
			// E'...' strings treat backslash as an escape.
			esc := i > 0 && (sql[i-1] == 'E' || sql[i-1] == 'e') && (i < 2 || !isIdentByte(sql[i-2]))
			j := i + 1
			for j < n {
				if esc && sql[j] == '\\' {
					j += 2
					continue
				}
				if sql[j] == '\'' {
					if j+1 < n && sql[j+1] == '\'' {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
			cur.WriteString(sql[i:min(j, n)])
			i = min(j, n)

		case c == '"':
			j := i + 1
			for j < n {
				if sql[j] == '"' {
					if j+1 < n && sql[j+1] == '"' {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
			cur.WriteString(sql[i:min(j, n)])
			i = min(j, n)

		case c == '$' && (i == 0 || !isIdentByte(sql[i-1])):
			// $tag$ ... $tag$ ; a tag can't start with a digit ($1 is a parameter).
			j := i + 1
			for j < n && isIdentByte(sql[j]) && sql[j] != '$' {
				j++
			}
			if j < n && sql[j] == '$' && (j == i+1 || sql[i+1] < '0' || sql[i+1] > '9') {
				tag := sql[i : j+1]
				end := strings.Index(sql[j+1:], tag)
				if end < 0 {
					cur.WriteString(sql[i:])
					i = n
				} else {
					stop := j + 1 + end + len(tag)
					cur.WriteString(sql[i:stop])
					i = stop
				}
				continue
			}
			cur.WriteByte(c)
			i++

		case c == ';':
			flush()
			i++

		default:
			cur.WriteByte(c)
			i++
		}
	}
	flush()
	return out
}
