package shsurvey

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// glsl_py.py: the emitted material code is valid in GLSL and in Python. GLSLPrelude is the viewer's helper text;
// PythonHelpers and Execute / Eval run the same statements here.

const GLSLPrelude = `float rcp(float x){return 1.0/x;}
float rsq(float x){return inversesqrt(abs(x));}
float dpow(float a,float b){return pow(abs(a),b);}
float cmp(float a,float b,float c){return a>=0.0?b:c;}
float slt(float a,float b){return a<b?1.0:0.0;}
float sge(float a,float b){return a>=b?1.0:0.0;}
vec4 tx(sampler2D s,float u,float v){return texture2D(s,vec2(u,v));}`

// Vec is glsl_py.Vec.
type Vec struct{ X, Y, Z, W float64 }

// Env is the evaluation environment: float64, int, *Vec and Func values.
type Env map[string]any

// Func is a callable of the environment.
type Func func(args ...any) (any, error)

func toFloat(v any) (float64, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case int:
		return float64(x), nil
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	}
	return 0, fmt.Errorf("TypeError: unsupported operand %T", v)
}

func floats(args []any, n int) ([]float64, error) {
	if len(args) != n {
		return nil, fmt.Errorf("TypeError: expected %d arguments, got %d", n, len(args))
	}
	out := make([]float64, n)
	for i, a := range args {
		f, err := toFloat(a)
		if err != nil {
			return nil, err
		}
		out[i] = f
	}
	return out, nil
}

// wrap1 and friends turn a float function that may raise (via panic) into a Func.
func guard(f func() float64) (res any, err error) {
	err = catch(func() { res = f() })
	return
}

// PythonHelpers is glsl_py.python_helpers: texture(register, u, v) gives the four channels.
func PythonHelpers(texture func(register int, u, v float64) [4]float64) Env {
	f1 := func(fn func(x float64) float64) Func {
		return func(args ...any) (any, error) {
			a, err := floats(args, 1)
			if err != nil {
				return nil, err
			}
			return guard(func() float64 { return fn(a[0]) })
		}
	}
	f2 := func(fn func(a, b float64) float64) Func {
		return func(args ...any) (any, error) {
			a, err := floats(args, 2)
			if err != nil {
				return nil, err
			}
			return guard(func() float64 { return fn(a[0], a[1]) })
		}
	}
	f3 := func(fn func(a, b, c float64) float64) Func {
		return func(args ...any) (any, error) {
			a, err := floats(args, 3)
			if err != nil {
				return nil, err
			}
			return guard(func() float64 { return fn(a[0], a[1], a[2]) })
		}
	}
	varMax := func(isMax bool) Func {
		return func(args ...any) (any, error) {
			if len(args) < 2 {
				return nil, fmt.Errorf("TypeError: max/min expected at least 2 arguments")
			}
			best, err := toFloat(args[0])
			if err != nil {
				return nil, err
			}
			for _, a := range args[1:] {
				x, err := toFloat(a)
				if err != nil {
					return nil, err
				}
				if isMax {
					if x > best {
						best = x
					}
				} else if x < best {
					best = x
				}
			}
			return best, nil
		}
	}
	return Env{
		"rcp": f1(func(x float64) float64 {
			if x != 0 {
				return 1.0 / x
			}
			return math.Inf(1)
		}),
		"rsq": f1(func(x float64) float64 {
			x = math.Abs(x)
			if x > 0 {
				return 1.0 / math.Sqrt(x)
			}
			return math.Inf(1)
		}),
		"dpow": f2(func(a, b float64) float64 { return PyPow(math.Abs(a), b) }),
		"cmp": f3(func(a, b, c float64) float64 {
			if a >= 0 {
				return b
			}
			return c
		}),
		"slt": f2(func(a, b float64) float64 {
			if a < b {
				return 1
			}
			return 0
		}),
		"sge": f2(func(a, b float64) float64 {
			if a >= b {
				return 1
			}
			return 0
		}),
		"clamp": f3(func(x, low, high float64) float64 { return PyMin(high, PyMax(low, x)) }),
		"mix":   f3(func(a, b, t float64) float64 { return float64(a*(1-t)) + float64(b*t) }),
		"fract": f1(func(x float64) float64 { return x - PyFloor(x) }),
		"tx": func(args ...any) (any, error) {
			if len(args) != 3 {
				return nil, fmt.Errorf("TypeError: tx expected 3 arguments")
			}
			reg, err := toFloat(args[0])
			if err != nil {
				return nil, err
			}
			u, err := toFloat(args[1])
			if err != nil {
				return nil, err
			}
			v, err := toFloat(args[2])
			if err != nil {
				return nil, err
			}
			c := texture(int(reg), u, v)
			return &Vec{c[0], c[1], c[2], c[3]}, nil
		},
		"exp2": f1(func(x float64) float64 { return PyPow(2.0, x) }),
		"log2": f1(PyLog2),
		"cos":  f1(PyCos),
		"sin":  f1(PySin),
		"abs":  f1(math.Abs),
		"max":  varMax(true),
		"min":  varMax(false),
	}
}

var statementRe = regexp.MustCompile(`^(?:float|vec4) (\w+) = (.*);$`)

// Execute is glsl_py.execute: runs the statements in env (each defines one name).
func Execute(statements []string, env Env) error {
	for _, line := range statements {
		m := statementRe.FindStringSubmatch(line)
		if m == nil {
			return fmt.Errorf("AttributeError: statement does not match: %q", line)
		}
		v, err := Eval(m[2], env)
		if err != nil {
			return err
		}
		env[m[1]] = v
	}
	return nil
}

// ---------------------------------------------------------------- expression evaluator (Python eval subset)

type exprNode struct {
	kind  byte // 'n' number, 'i' integer number, 'v' name, 'c' call, 'a' attribute, 'u' unary, 'b' binary
	num   float64
	name  string
	op    byte
	left  *exprNode
	right *exprNode
	args  []*exprNode
}

var (
	exprCache   = map[string]*exprNode{}
	exprCacheMu sync.Mutex
)

// Eval is eval(text, {'__builtins__': {}}, env) for the expressions the generated code uses: numbers, names,
// calls, attributes (.x .y .z .w), unary + -, binary + - * /, parentheses.
func Eval(text string, env Env) (any, error) {
	exprCacheMu.Lock()
	node, ok := exprCache[text]
	exprCacheMu.Unlock()
	if !ok {
		p := &exprParser{s: text}
		var err error
		node, err = p.parse()
		if err != nil {
			return nil, err
		}
		exprCacheMu.Lock()
		exprCache[text] = node
		exprCacheMu.Unlock()
	}
	return evalNode(node, env)
}

type exprParser struct {
	s   string
	pos int
}

func (p *exprParser) skip() {
	for p.pos < len(p.s) && (p.s[p.pos] == ' ' || p.s[p.pos] == '\t') {
		p.pos++
	}
}

func (p *exprParser) parse() (*exprNode, error) {
	n, err := p.expr()
	if err != nil {
		return nil, err
	}
	p.skip()
	if p.pos != len(p.s) {
		return nil, fmt.Errorf("SyntaxError: unexpected %q in %q", p.s[p.pos:], p.s)
	}
	return n, nil
}

func (p *exprParser) expr() (*exprNode, error) {
	left, err := p.term()
	if err != nil {
		return nil, err
	}
	for {
		p.skip()
		if p.pos < len(p.s) && (p.s[p.pos] == '+' || p.s[p.pos] == '-') {
			op := p.s[p.pos]
			p.pos++
			right, err := p.term()
			if err != nil {
				return nil, err
			}
			left = &exprNode{kind: 'b', op: op, left: left, right: right}
			continue
		}
		return left, nil
	}
}

func (p *exprParser) term() (*exprNode, error) {
	left, err := p.unary()
	if err != nil {
		return nil, err
	}
	for {
		p.skip()
		if p.pos < len(p.s) && (p.s[p.pos] == '*' || p.s[p.pos] == '/') {
			op := p.s[p.pos]
			p.pos++
			right, err := p.unary()
			if err != nil {
				return nil, err
			}
			left = &exprNode{kind: 'b', op: op, left: left, right: right}
			continue
		}
		return left, nil
	}
}

func (p *exprParser) unary() (*exprNode, error) {
	p.skip()
	if p.pos < len(p.s) && (p.s[p.pos] == '-' || p.s[p.pos] == '+') {
		op := p.s[p.pos]
		p.pos++
		x, err := p.unary()
		if err != nil {
			return nil, err
		}
		return &exprNode{kind: 'u', op: op, left: x}, nil
	}
	return p.postfix()
}

func (p *exprParser) postfix() (*exprNode, error) {
	n, err := p.atom()
	if err != nil {
		return nil, err
	}
	for {
		p.skip()
		if p.pos >= len(p.s) {
			return n, nil
		}
		switch p.s[p.pos] {
		case '(':
			p.pos++
			var args []*exprNode
			p.skip()
			if p.pos < len(p.s) && p.s[p.pos] == ')' {
				p.pos++
			} else {
				for {
					a, err := p.expr()
					if err != nil {
						return nil, err
					}
					args = append(args, a)
					p.skip()
					if p.pos < len(p.s) && p.s[p.pos] == ',' {
						p.pos++
						continue
					}
					if p.pos < len(p.s) && p.s[p.pos] == ')' {
						p.pos++
						break
					}
					return nil, fmt.Errorf("SyntaxError: bad call in %q", p.s)
				}
			}
			n = &exprNode{kind: 'c', left: n, args: args}
		case '.':
			p.pos++
			start := p.pos
			for p.pos < len(p.s) && (isLetter(p.s[p.pos]) || isDigit(p.s[p.pos]) || p.s[p.pos] == '_') {
				p.pos++
			}
			n = &exprNode{kind: 'a', left: n, name: p.s[start:p.pos]}
		default:
			return n, nil
		}
	}
}

func (p *exprParser) atom() (*exprNode, error) {
	p.skip()
	if p.pos >= len(p.s) {
		return nil, fmt.Errorf("SyntaxError: unexpected end of %q", p.s)
	}
	c := p.s[p.pos]
	if c == '(' {
		p.pos++
		n, err := p.expr()
		if err != nil {
			return nil, err
		}
		p.skip()
		if p.pos >= len(p.s) || p.s[p.pos] != ')' {
			return nil, fmt.Errorf("SyntaxError: missing ) in %q", p.s)
		}
		p.pos++
		return n, nil
	}
	if isDigit(c) || c == '.' {
		start := p.pos
		isFloat := false
		for p.pos < len(p.s) && (isDigit(p.s[p.pos]) || p.s[p.pos] == '.') {
			if p.s[p.pos] == '.' {
				isFloat = true
			}
			p.pos++
		}
		if p.pos < len(p.s) && (p.s[p.pos] == 'e' || p.s[p.pos] == 'E') {
			q := p.pos + 1
			if q < len(p.s) && (p.s[q] == '+' || p.s[q] == '-') {
				q++
			}
			if q < len(p.s) && isDigit(p.s[q]) {
				for q < len(p.s) && isDigit(p.s[q]) {
					q++
				}
				p.pos = q
				isFloat = true
			}
		}
		f, err := strconv.ParseFloat(p.s[start:p.pos], 64)
		if err != nil {
			if ne, ok := err.(*strconv.NumError); !ok || ne.Err != strconv.ErrRange {
				return nil, fmt.Errorf("SyntaxError: bad number %q", p.s[start:p.pos])
			}
		}
		if isFloat {
			return &exprNode{kind: 'n', num: f}, nil
		}
		return &exprNode{kind: 'i', num: f}, nil
	}
	if isLetter(c) || c == '_' {
		start := p.pos
		for p.pos < len(p.s) && (isLetter(p.s[p.pos]) || isDigit(p.s[p.pos]) || p.s[p.pos] == '_') {
			p.pos++
		}
		return &exprNode{kind: 'v', name: p.s[start:p.pos]}, nil
	}
	return nil, fmt.Errorf("SyntaxError: unexpected %q in %q", string(c), p.s)
}

func evalNode(n *exprNode, env Env) (any, error) {
	switch n.kind {
	case 'n':
		return n.num, nil
	case 'i':
		return int(n.num), nil
	case 'v':
		v, ok := env[n.name]
		if !ok {
			return nil, fmt.Errorf("NameError: name '%s' is not defined", n.name)
		}
		return v, nil
	case 'a':
		v, err := evalNode(n.left, env)
		if err != nil {
			return nil, err
		}
		vec, ok := v.(*Vec)
		if !ok {
			return nil, fmt.Errorf("AttributeError: no attribute '%s'", n.name)
		}
		switch n.name {
		case "x":
			return vec.X, nil
		case "y":
			return vec.Y, nil
		case "z":
			return vec.Z, nil
		case "w":
			return vec.W, nil
		}
		return nil, fmt.Errorf("AttributeError: 'Vec' object has no attribute '%s'", n.name)
	case 'c':
		fv, err := evalNode(n.left, env)
		if err != nil {
			return nil, err
		}
		f, ok := fv.(Func)
		if !ok {
			if ff, ok2 := fv.(func(args ...any) (any, error)); ok2 {
				f = ff
			} else {
				return nil, fmt.Errorf("TypeError: not callable")
			}
		}
		args := make([]any, len(n.args))
		for i, a := range n.args {
			args[i], err = evalNode(a, env)
			if err != nil {
				return nil, err
			}
		}
		return f(args...)
	case 'u':
		v, err := evalNode(n.left, env)
		if err != nil {
			return nil, err
		}
		if i, ok := v.(int); ok {
			if n.op == '-' {
				return -i, nil
			}
			return i, nil
		}
		x, err := toFloat(v)
		if err != nil {
			return nil, err
		}
		if n.op == '-' {
			return -x, nil
		}
		return x, nil
	case 'b':
		l, err := evalNode(n.left, env)
		if err != nil {
			return nil, err
		}
		r, err := evalNode(n.right, env)
		if err != nil {
			return nil, err
		}
		li, lok := l.(int)
		ri, rok := r.(int)
		if lok && rok && n.op != '/' {
			switch n.op {
			case '+':
				return li + ri, nil
			case '-':
				return li - ri, nil
			default:
				return li * ri, nil
			}
		}
		a, err := toFloat(l)
		if err != nil {
			return nil, err
		}
		b, err := toFloat(r)
		if err != nil {
			return nil, err
		}
		switch n.op {
		case '+':
			return a + b, nil
		case '-':
			return a - b, nil
		case '*':
			return a * b, nil
		}
		if b == 0 {
			return nil, fmt.Errorf("%w: division by zero", ErrZeroDivision)
		}
		return a / b, nil
	}
	return nil, fmt.Errorf("internal: bad expression node")
}

// EvalFloat is Eval for a float result.
func EvalFloat(text string, env Env) (float64, error) {
	v, err := Eval(text, env)
	if err != nil {
		return 0, err
	}
	return toFloat(v)
}

var _ = strings.TrimSpace
