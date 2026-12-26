"use strict";

// EXP-2/3. Parse only. The Workflow service checks types and evaluates the tree.
// Numeric tokens retain their spelling even outside the exact range of browser numbers.
(() => {
  const tr = globalThis.PoutineUI?.translator("admin") || (s => s);
  const MAX_EXPRESSION_LENGTH = 2000;
  const MAX_NODES = 400;
  const MAX_DEPTH = 40;
  const FUNCTIONS = new Map([
    ["length", {min: 1, max: 1}],
    ["contains", {min: 2, max: 2}],
    ["has", {min: 2, max: 2}],
    ["isSet", {min: 1, max: 1}],
    ["default", {min: 2, max: 2}],
    ["get", {min: 2, max: 3}],
    ["keys", {min: 1, max: 1}],
    ["values", {min: 1, max: 1}],
    ["indexOf", {min: 2, max: 2}],
    ["startsWith", {min: 2, max: 2}],
    ["endsWith", {min: 2, max: 2}],
    ["lower", {min: 1, max: 1}],
    ["upper", {min: 1, max: 1}],
    ["trim", {min: 1, max: 1}],
    ["replace", {min: 3, max: 3}],
    ["substring", {min: 2, max: 3}],
    ["split", {min: 2, max: 2}],
    ["join", {min: 2, max: 2}],
    ["json", {min: 1, max: 1}],
    ["toJson", {min: 1, max: 1}],
    ["string", {min: 1, max: 1}],
    ["int", {min: 1, max: 1}],
    ["number", {min: 1, max: 1}],
    ["now", {min: 0, max: 0}],
    ["time", {min: 1, max: 2}],
    ["formatTime", {min: 2, max: 2}],
    ["hour", {min: 2, max: 2}],
    ["minute", {min: 2, max: 2}],
    ["weekday", {min: 2, max: 2}],
    ["day", {min: 2, max: 2}],
    ["month", {min: 2, max: 2}],
    ["year", {min: 2, max: 2}],
    ["minutes", {min: 1, max: 1}],
    ["hours", {min: 1, max: 1}],
    ["days", {min: 1, max: 1}]
  ]);

  class SyntaxProblem extends Error {
    constructor(position) {
      super(tr("Check the expression syntax."))
      this.position = position
    }
  }

  const isIdentStart = (c) => c === '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
  const isDigit = (c) => c >= '0' && c <= '9'
  const isWord = (c) => isIdentStart(c) || isDigit(c)

  function lex(src) {
    const toks = []
    let i = 0
    while (i < src.length) {
      const c = src[i]
      if (c === ' ' || c === '\t' || c === '\n' || c === '\r') {
        i++
      } else if (isDigit(c)) {
        let j = i
        while (j < src.length && isDigit(src[j])) j++
        if (j + 1 < src.length && src[j] === '.' && isDigit(src[j + 1])) {
          j++
          while (j < src.length && isDigit(src[j])) j++
        }
        if (j < src.length && isWord(src[j])) throw new SyntaxProblem(i)
        toks.push({ kind: 'num', text: src.slice(i, j), start: i, end: j })
        i = j
      } else if (c === '"') {
        let j = i + 1
        let out = ''
        let closed = false
        while (j < src.length) {
          const ch = src[j]
          if (ch === '\\' && j + 1 < src.length && (src[j + 1] === '"' || src[j + 1] === '\\')) {
            out += src[j + 1]
            j += 2
            continue
          }
          if (ch === '"') {
            closed = true
            j++
            break
          }
          out += ch
          j++
        }
        if (!closed) throw new SyntaxProblem(i)
        toks.push({ kind: 'str', text: out, start: i, end: j })
        i = j
      } else if (c === '`') {
        let j = i + 1
        while (j < src.length && src[j] !== '`' && src[j] !== '\n') j++
        if (j >= src.length || src[j] !== '`') throw new SyntaxProblem(i)
        if (j === i + 1) throw new SyntaxProblem(i)
        toks.push({ kind: 'ident', text: src.slice(i + 1, j), start: i, end: j + 1, quoted: true })
        i = j + 1
      } else if (isIdentStart(c)) {
        let j = i + 1
        while (j < src.length) {
          if (isWord(src[j])) {
            j++
            continue
          }
          if ((src[j] === '.' || src[j] === '-') && j + 1 < src.length && isWord(src[j + 1])) {
            j += 2
            continue
          }
          break
        }
        toks.push({ kind: 'ident', text: src.slice(i, j), start: i, end: j })
        i = j
      } else {
        const two = src.slice(i, i + 2)
        if (['==', '!=', '<=', '>=', '&&', '||'].includes(two)) {
          toks.push({ kind: 'op', text: two, start: i, end: i + 2 })
          i += 2
        } else if ('<>!+-*/%()[]{},:'.includes(c)) {
          toks.push({ kind: 'op', text: c, start: i, end: i + 1 })
          i++
        } else {
          throw new SyntaxProblem(i)
        }
      }
    }
    toks.push({ kind: 'eof', text: '', start: src.length, end: src.length })
    return toks
  }

  const BINARY_PREC = { '||': 1, '&&': 2, '==': 3, '!=': 3, '<': 4, '<=': 4, '>': 4, '>=': 4, '+': 5, '-': 5, '*': 6, '/': 6, '%': 6 }
  const INT64_MIN = -(1n << 63n)
  const INT64_MAX = (1n << 63n) - 1n

  class Parser {
    pos = 0
    nodes = 0
    depth = 0
    variables = []
    usesClock = false
    constructor(toks) {
      this.toks = toks
    }

    peek() {
      return this.toks[this.pos]
    }
    next() {
      const t = this.toks[this.pos]
      if (t.kind !== 'eof') this.pos++
      return t
    }
    isOp(s) {
      const t = this.peek()
      return t.kind === 'op' && t.text === s
    }
    expectOp(s) {
      if (!this.isOp(s)) {
        const t = this.peek()
        throw new SyntaxProblem(t.start)
      }
      this.next()
    }
    count() {
      if (++this.nodes > MAX_NODES) throw new SyntaxProblem(this.peek().start)
    }

    parseAll() {
      const root = this.parseBinary(1)
      const t = this.peek()
      if (t.kind !== 'eof') throw new SyntaxProblem(t.start)
      return root
    }

    parseBinary(minPrec) {
      if (++this.depth > MAX_DEPTH) throw new SyntaxProblem(this.peek().start)
      try {
        let left = this.parseUnary()
        for (;;) {
          const t = this.peek()
          const prec = t.kind === 'op' ? BINARY_PREC[t.text] : undefined
          if (prec === undefined || prec < minPrec) return left
          this.next()
          const right = this.parseBinary(prec + 1)
          this.count()
          left = { t: 'binary', op: t.text, l: left, r: right }
        }
      } finally {
        this.depth--
      }
    }

    parseUnary() {
      const t = this.peek()
      if (t.kind === 'op' && (t.text === '!' || t.text === '-' || t.text === '+')) {
        this.next()
        const n = this.peek()
        // A sign directly before a number is part of the number, so -3 is the literal -3 (and the smallest int64 is writable).
        if ((t.text === '-' || t.text === '+') && n.kind === 'num' && n.start === t.end) {
          this.next()
          checkNumber(n, t.text === '-')
          this.count()
          const lit = { t: 'num', text: (t.text === '-' ? '-' : '') + n.text, isInt: !n.text.includes('.') }
          return this.parsePostfix(lit)
        }
        if (++this.depth > MAX_DEPTH) throw new SyntaxProblem(t.start)
        const x = this.parseUnary()
        this.depth--
        this.count()
        return { t: 'unary', op: t.text, x }
      }
      return this.parsePostfix(this.parsePrimary())
    }

    parsePostfix(x) {
      while (this.isOp('[')) {
        this.next()
        const i = this.parseBinary(1)
        this.expectOp(']')
        this.count()
        x = { t: 'index', x, i }
      }
      return x
    }

    parsePrimary() {
      const t = this.next()
      this.count()
      if (t.kind === 'num') {
        checkNumber(t, false)
        return { t: 'num', text: t.text, isInt: !t.text.includes('.') }
      }
      if (t.kind === 'str') return { t: 'str', value: t.text }
      if (t.kind === 'ident') {
        if (!t.quoted) {
          if (t.text === 'true') return { t: 'bool', value: true }
          if (t.text === 'false') return { t: 'bool', value: false }
          if (t.text === 'null') return { t: 'null' }
        }
        if (this.isOp('(')) {
          if (t.quoted) throw new SyntaxProblem(t.start)
          return this.parseCall(t)
        }
        if (!this.variables.includes(t.text)) this.variables.push(t.text)
        return { t: 'ident', name: t.text }
      }
      if (t.kind === 'op') {
        if (t.text === '(') {
          const inner = this.parseBinary(1)
          this.expectOp(')')
          return inner
        }
        if (t.text === '[') {
          const items = []
          while (!this.isOp(']')) {
            if (items.length > 0) this.expectOp(',')
            items.push(this.parseBinary(1))
          }
          this.next()
          return { t: 'list', items }
        }
        if (t.text === '{') {
          const keys = []
          const vals = []
          while (!this.isOp('}')) {
            if (keys.length > 0) this.expectOp(',')
            keys.push(this.parseBinary(1))
            this.expectOp(':')
            vals.push(this.parseBinary(1))
          }
          this.next()
          return { t: 'map', keys, vals }
        }
      }
      throw new SyntaxProblem(t.start)
    }

    parseCall(name) {
      if (name.text === 'now') this.usesClock = true
      const fn = FUNCTIONS.get(name.text)
      if (!fn) throw new SyntaxProblem(name.start)
      this.next() // (
      const args = []
      while (!this.isOp(')')) {
        if (args.length > 0) this.expectOp(',')
        args.push(this.parseBinary(1))
      }
      this.next()
      if (args.length < fn.min || args.length > fn.max) {
        throw new SyntaxProblem(name.start)
      }
      return { t: 'call', name: name.text, args }
    }
  }

  function checkNumber(t, negative) {
    const txt = (negative ? '-' : '') + t.text
    if (t.text.includes('.')) {
      if (txt.length > 120) throw new SyntaxProblem(t.start)
      return
    }
    const n = BigInt(txt)
    if (n < INT64_MIN || n > INT64_MAX) throw new SyntaxProblem(t.start)
  }

  // Also bound the finished syntax tree, including chained indexes.
  function checkDepth(node, depth) {
    if (depth > MAX_DEPTH) throw new SyntaxProblem(0)
    const children = node.args || node.items || (
      node.t === 'map' ? [...node.keys, ...node.vals] :
      node.t === 'binary' ? [node.l, node.r] :
      node.t === 'index' ? [node.x, node.i] :
      node.t === 'unary' ? [node.x] : [])
    for (const child of children) checkDepth(child, depth + 1)
  }

  function parse(source) {
    if (typeof source !== 'string' || source.length > 2 * MAX_EXPRESSION_LENGTH || Array.from(source).length > MAX_EXPRESSION_LENGTH) throw new SyntaxProblem(MAX_EXPRESSION_LENGTH)
    const parser = new Parser(lex(source))
    const ast = parser.parseAll()
    checkDepth(ast, 1)
    return {variables: parser.variables, usesClock: parser.usesClock, ast}
  }

  function quoteName(name) {
    try {
      const toks = lex(name)
      if (toks.length === 2 && toks[0].kind === 'ident' && !toks[0].quoted && toks[0].end === name.length && !['true', 'false', 'null'].includes(name)) return name
    } catch {
      // not a plain name: fall through to quoting
    }
    return '`' + name + '`'
  }

  /** Text as an expression literal: "..." with every backslash and quote escaped, so it reads back as exactly the same text. */
  function quoteText(text) {
    return '"' + text.replace(/\\/g, '\\\\').replace(/"/g, '\\"') + '"'
  }

  globalThis.PoutineExpression = Object.freeze({parse, quoteName, quoteText});
})();
