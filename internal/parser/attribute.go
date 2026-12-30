package parser

import (
	"strings"

	"github.com/rune-task-runner/rune/internal/ast"
	"github.com/rune-task-runner/rune/internal/diag"
	"github.com/rune-task-runner/rune/internal/token"
)

// parseAttributeLine parses one "[ item, item, ... ]" line of attributes and
// consumes the trailing NEWLINE.
func (p *parser) parseAttributeLine() []*ast.Attribute {
	p.advance() // consume LBRACK
	var attrs []*ast.Attribute
	if p.curKind() != token.RBRACK {
		if a := p.parseAttrItem(); a != nil {
			attrs = append(attrs, a)
		}
		for p.curKind() == token.COMMA {
			p.advance()
			if a := p.parseAttrItem(); a != nil {
				attrs = append(attrs, a)
			}
		}
	}
	p.expect(token.RBRACK, "to close attribute list")
	p.expect(token.NEWLINE, "after attribute list")
	return attrs
}

func (p *parser) parseAttrItem() *ast.Attribute {
	name, ok := p.expect(token.IDENT, "attribute name")
	if !ok {
		return nil
	}
	a := &ast.Attribute{Kind: name.Lit, Sp: name.Span}

	switch name.Lit {
	case ast.AttrPrivate, ast.AttrParallel, ast.AttrLinux, ast.AttrMacos,
		ast.AttrWindows, ast.AttrUnix, ast.AttrNoCD, ast.AttrNetwork,
		ast.AttrNoExitMessage, ast.AttrContext, ast.AttrReadonly, ast.AttrAgentSummary,
		ast.AttrReuse:
		// No arguments (confirm may also be bare).
		return a

	case ast.AttrConfirm:
		if p.curKind() == token.LPAREN {
			p.advance()
			if s, ok := p.accept(token.STRING); ok {
				a.Str = s.Lit
			}
			rp, _ := p.expect(token.RPAREN, "to close confirm(...)")
			a.Sp = name.Span.To(rp.Span)
		}
		return a

	case ast.AttrGroup, ast.AttrDoc, ast.AttrScript, ast.AttrWorkingDirectory, ast.AttrReturns:
		a.Str = p.parseSingleStringArg(name.Lit)
		return a

	case ast.AttrApplies:
		// The span covers the argument too: every error about the binding
		// points at the whole attribute (spec 051).
		if _, ok := p.expect(token.LPAREN, "to open applies(...)"); !ok {
			return a
		}
		if s, ok := p.accept(token.STRING); ok {
			a.Str = s.Lit
		} else {
			p.codef(diag.CodeInvalidAttribute, p.cur().Span, "applies(...) requires a string argument")
		}
		if rp, ok := p.expect(token.RPAREN, "to close applies(...)"); ok {
			a.Sp = name.Span.To(rp.Span)
		}
		return a

	case ast.AttrEnv, ast.AttrParamDoc:
		p.expect(token.LPAREN, "to open "+name.Lit+"(...)")
		if s, ok := p.accept(token.STRING); ok {
			a.Str = s.Lit
		}
		p.expect(token.COMMA, "between "+name.Lit+" arguments")
		if s, ok := p.accept(token.STRING); ok {
			a.Str2 = s.Lit
		}
		rp, _ := p.expect(token.RPAREN, "to close "+name.Lit+"(...)")
		a.Sp = name.Span.To(rp.Span)
		return a

	case ast.AttrCache:
		p.parseCacheArgs(a)
		return a

	case ast.AttrAgentAllow:
		p.parseNamedStringArgs(a, "a parameter name", "the value agents may pass")
		return a

	case ast.AttrPlan:
		p.parseNamedStringArgs(a, "an argument name", "the argument's value")
		return a

	case ast.AttrAgentOutput:
		p.parseNamedStringArgs(a, "an argument name", "a number of lines")
		return a

	case ast.AttrProblems:
		p.parseAdapterArgs(a, "an adapter name: "+ast.ProblemAdapterNames())
		return a

	case ast.AttrVerify:
		p.parseAdapterArgs(a, "a command")
		return a

	case ast.AttrSecret:
		p.parseAdapterArgs(a, "a variable name")
		return a

	case ast.AttrAffected:
		// Bare, or an adapter with its arguments (spec 065).
		if p.curKind() == token.LPAREN {
			p.parseAdapterArgs(a, "an adapter name: "+ast.AffectedAdapterGo)
		}
		return a

	case ast.AttrService:
		p.parseNamedStringArgs(a, "an argument name", "the argument's value")
		return a

	default:
		// Unknown attribute: parse and discard any parenthesized payload so the
		// analyzer can report it without a parse cascade.
		if p.curKind() == token.LPAREN {
			p.skipBalancedParens()
		}
		p.codef(diag.CodeInvalidAttribute, name.Span, "unknown attribute %q", name.Lit)
		return a
	}
}

func (p *parser) parseSingleStringArg(attr string) string {
	if _, ok := p.expect(token.LPAREN, "to open "+attr+"(...)"); !ok {
		return ""
	}
	var val string
	if s, ok := p.accept(token.STRING); ok {
		val = s.Lit
	} else {
		p.codef(diag.CodeInvalidAttribute, p.cur().Span, "%s(...) requires a string argument", attr)
	}
	p.expect(token.RPAREN, "to close "+attr+"(...)")
	return val
}

func (p *parser) parseCacheArgs(a *ast.Attribute) {
	if _, ok := p.expect(token.LPAREN, "to open cache(...)"); !ok {
		return
	}
	for p.curKind() != token.RPAREN && p.curKind() != token.NEWLINE && p.curKind() != token.EOF {
		key, ok := p.expect(token.IDENT, "cache argument name")
		if !ok {
			break
		}
		p.expect(token.EQUALS, "after cache argument name")
		list := p.parseExprList()
		switch key.Lit {
		case "inputs":
			a.Inputs = list
		case "outputs":
			a.Outputs = list
			a.HasOutputs = true
		default:
			p.codef(diag.CodeInvalidAttribute, key.Span, "unknown cache argument %q (expected inputs/outputs)", key.Lit)
		}
		if _, ok := p.accept(token.COMMA); !ok {
			break
		}
	}
	rp, _ := p.expect(token.RPAREN, "to close cache(...)")
	a.Sp = a.Sp.To(rp.Span)
}

// parseNamedStringArgs parses name(key="value", ...) into a.Allow: at least
// one pair, each a name, "=", and a string literal. agent-allow (spec 050) and
// plan (spec 051) share it. It stops at the first piece that is missing and
// skips to the closing parenthesis, so one mistake gives one error.
func (p *parser) parseNamedStringArgs(a *ast.Attribute, nameWhat, valueWhat string) {
	if _, ok := p.expect(token.LPAREN, "to open "+a.Kind+"(...)"); !ok {
		return
	}
	if p.parseNamedStrings(a, nameWhat, valueWhat) {
		if rp, ok := p.expect(token.RPAREN, "to close "+a.Kind+"(...)"); ok {
			a.Sp = a.Sp.To(rp.Span)
			return
		}
	}
	p.skipToCloseParen()
	if rp, ok := p.accept(token.RPAREN); ok {
		a.Sp = a.Sp.To(rp.Span)
	}
}

// parseAdapterArgs parses name("adapter", key="value", ...): the positional
// string into a.Str, then named string arguments into a.Allow, as
// parseNamedStringArgs does. [problems] (spec 063), [affected] (spec 065),
// [verify] (spec 066) and [secret] (spec 067) share it; what names the string for the error of a
// missing one. One mistake gives one error.
func (p *parser) parseAdapterArgs(a *ast.Attribute, what string) {
	if _, ok := p.expect(token.LPAREN, "to open "+a.Kind+"(...)"); !ok {
		return
	}
	ok := false
	if s, found := p.accept(token.STRING); found {
		a.Str, a.StrSp = s.Lit, s.Span
		ok = true
		for ok && p.curKind() == token.COMMA {
			p.advance()
			ok = p.parseNamedStrings(a, "an argument name", "the argument's value")
		}
	} else {
		p.codef(diag.CodeInvalidAttribute, p.cur().Span, "%s(...) requires %s", a.Kind, what)
	}
	if ok {
		if rp, closed := p.expect(token.RPAREN, "to close "+a.Kind+"(...)"); closed {
			a.Sp = a.Sp.To(rp.Span)
			return
		}
	}
	p.skipToCloseParen()
	if rp, closed := p.accept(token.RPAREN); closed {
		a.Sp = a.Sp.To(rp.Span)
	}
}

// skipToCloseParen advances to the parenthesis that closes the group the
// parser is inside, for error recovery. It stops at the end of the attribute
// list or of the line when the group is not closed.
func (p *parser) skipToCloseParen() {
	depth := 0
	for {
		switch p.curKind() {
		case token.LPAREN:
			depth++
		case token.RPAREN:
			if depth == 0 {
				return
			}
			depth--
		case token.RBRACK, token.NEWLINE, token.EOF:
			return
		}
		p.advance()
	}
}

// parseNamedStrings parses the pairs up to the closing parenthesis. It
// returns false once it has reported a piece that is missing.
func (p *parser) parseNamedStrings(a *ast.Attribute, nameWhat, valueWhat string) bool {
	in := " in " + a.Kind + "(...)"
	_, noun, _ := strings.Cut(nameWhat, " ") // "a parameter name" without its article
	for {
		name, ok := p.expect(token.IDENT, "as "+nameWhat+in)
		if !ok {
			return false
		}
		if _, ok := p.expect(token.EQUALS, "after the "+noun+in); !ok {
			return false
		}
		value, ok := p.expect(token.STRING, "as "+valueWhat)
		if !ok {
			return false
		}
		a.Allow = append(a.Allow, &ast.AllowPredicate{
			Name: name.Lit, Value: value.Lit, NameSp: name.Span, ValueSp: value.Span,
		})
		if _, ok := p.accept(token.COMMA); !ok {
			return true
		}
	}
}

// skipBalancedParens consumes a balanced (...) group for error recovery.
func (p *parser) skipBalancedParens() {
	if p.curKind() != token.LPAREN {
		return
	}
	depth := 0
	for {
		switch p.curKind() {
		case token.LPAREN:
			depth++
			p.advance()
		case token.RPAREN:
			depth--
			p.advance()
			if depth == 0 {
				return
			}
		case token.NEWLINE, token.EOF:
			return
		default:
			p.advance()
		}
	}
}
