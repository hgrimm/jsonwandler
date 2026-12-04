package main

import "fmt"

// jsonErrorAt sucht in einem Strom von JSON-Werten die erste fehlerhafte Stelle.
// Läuft nur im Fehlerfall und liefert – unabhängig von der Go-Version und deren
// encoding/json-Implementierung – Byte-Position und eine deutsche Meldung.
func jsonErrorAt(s string) (pos int, msg string, found bool) {
	p := &jsonScan{s: s}
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(jsonScanErr)
			if !ok {
				panic(r)
			}
			pos, msg, found = e.pos, e.msg, true
		}
	}()
	for {
		p.ws()
		if p.i >= len(s) {
			return 0, "", false
		}
		p.value()
	}
}

type jsonScan struct {
	s string
	i int
}

type jsonScanErr struct {
	pos int
	msg string
}

func (p *jsonScan) fail(format string, a ...any) {
	panic(jsonScanErr{p.i, fmt.Sprintf(format, a...)})
}

func (p *jsonScan) peek() byte {
	if p.i >= len(p.s) {
		p.fail("unerwartetes Ende der Eingabe")
	}
	return p.s[p.i]
}

func (p *jsonScan) ws() {
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case ' ', '\t', '\n', '\r':
			p.i++
		default:
			return
		}
	}
}

func (p *jsonScan) value() {
	switch c := p.peek(); {
	case c == '{':
		p.object()
	case c == '[':
		p.array()
	case c == '"':
		p.str()
	case c == 't':
		p.literal("true")
	case c == 'f':
		p.literal("false")
	case c == 'n':
		p.literal("null")
	case c == '-' || (c >= '0' && c <= '9'):
		p.number()
	default:
		p.fail("Wert erwartet, %s gefunden", charDesc(p.s, p.i))
	}
}

func (p *jsonScan) object() {
	p.i++ // {
	p.ws()
	if p.peek() == '}' {
		p.i++
		return
	}
	for {
		p.ws()
		if p.peek() != '"' {
			p.fail("Objektschlüssel in Anführungszeichen erwartet, %s gefunden", charDesc(p.s, p.i))
		}
		p.str()
		p.ws()
		if p.peek() != ':' {
			p.fail("':' nach dem Objektschlüssel erwartet, %s gefunden", charDesc(p.s, p.i))
		}
		p.i++
		p.ws()
		p.value()
		p.ws()
		switch p.peek() {
		case ',':
			p.i++
		case '}':
			p.i++
			return
		default:
			p.fail("',' oder '}' erwartet, %s gefunden", charDesc(p.s, p.i))
		}
	}
}

func (p *jsonScan) array() {
	p.i++ // [
	p.ws()
	if p.peek() == ']' {
		p.i++
		return
	}
	for {
		p.ws()
		p.value()
		p.ws()
		switch p.peek() {
		case ',':
			p.i++
		case ']':
			p.i++
			return
		default:
			p.fail("',' oder ']' erwartet, %s gefunden", charDesc(p.s, p.i))
		}
	}
}

func (p *jsonScan) str() {
	p.i++ // "
	for {
		c := p.peek()
		switch {
		case c == '"':
			p.i++
			return
		case c == '\\':
			p.i++
			switch p.peek() {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				p.i++
			case 'u':
				p.i++
				for k := 0; k < 4; k++ {
					if !isHex(p.peek()) {
						p.fail(`ungültige \u-Escape-Sequenz (4 Hexziffern erwartet)`)
					}
					p.i++
				}
			default:
				p.fail("ungültige Escape-Sequenz \\%c", p.s[p.i])
			}
		case c < 0x20:
			p.fail(`Steuerzeichen im String – Zeilenumbrüche/Tabs als \n bzw. \t schreiben`)
		default:
			p.i++
		}
	}
}

func (p *jsonScan) digits() {
	if c := p.peek(); c < '0' || c > '9' {
		p.fail("ungültige Zahl: Ziffer erwartet, %s gefunden", charDesc(p.s, p.i))
	}
	for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
		p.i++
	}
}

func (p *jsonScan) number() {
	if p.s[p.i] == '-' {
		p.i++
	}
	if p.peek() == '0' {
		p.i++
	} else {
		p.digits()
	}
	if p.i < len(p.s) && p.s[p.i] == '.' {
		p.i++
		p.digits()
	}
	if p.i < len(p.s) && (p.s[p.i] == 'e' || p.s[p.i] == 'E') {
		p.i++
		if p.i < len(p.s) && (p.s[p.i] == '+' || p.s[p.i] == '-') {
			p.i++
		}
		p.digits()
	}
}

func (p *jsonScan) literal(word string) {
	for k := 0; k < len(word); k++ {
		if p.peek() != word[k] {
			p.fail("ungültiger Wert – %q erwartet", word)
		}
		p.i++
	}
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func charDesc(s string, i int) string {
	if i >= len(s) {
		return "Ende der Eingabe"
	}
	r := []rune(s[i:min(len(s), i+4)])
	return fmt.Sprintf("%q", r[0])
}
