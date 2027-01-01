import { json } from '@codemirror/lang-json'
import { StreamLanguage, type Language, type StringStream } from '@codemirror/language'
import { highlightCode, tagHighlighter, tags as t } from '@lezer/highlight'

export type CodeLanguage = 'sql' | 'json' | 'text'

const KEYWORDS = new Set('select foreach do incase from where group by case when then else end as and or not in like between is null'.split(' '))
const FIELDS = new Set('payload clientid username topic qos retain timestamp peerhost'.split(' '))

/** Follows the rule engine's lexer: "…" is a topic, '…' a string, both may span lines. */
function sqlToken(stream: StringStream, state: { quote: string }) {
  if (!state.quote) {
    if (stream.eatSpace()) return null
    if (stream.peek() === '"' || stream.peek() === "'") state.quote = stream.next()!
  }
  const { quote } = state
  if (quote) {
    while (!stream.eol()) {
      // A doubled quote stands for itself.
      if (stream.next() === quote && !stream.eat(quote)) {
        state.quote = ''
        break
      }
    }
    return quote === '"' ? 'topic' : 'string'
  }
  if (stream.match(/^\d[\d.]*([eE][+-]?\d+)?/)) return 'number'
  const word = stream.match(/^[A-Za-z_$][A-Za-z0-9_$]*/) as RegExpMatchArray | null
  if (word) {
    const name = word[0].toLowerCase()
    if (KEYWORDS.has(name)) return 'keyword'
    if (name === 'true' || name === 'false') return 'atom'
    if (stream.match(/^\s*\(/, false)) return 'fn'
    return FIELDS.has(name) ? 'field' : null
  }
  if (stream.match(/^(!=|<>|<=|>=|=~|!~|[=<>+\-*/%])/)) return 'operator'
  stream.next()
  return 'punctuation'
}

const sql = StreamLanguage.define<{ quote: string }>({
  startState: () => ({ quote: '' }),
  token: sqlToken,
  tokenTable: {
    topic: t.special(t.string),
    fn: t.function(t.variableName),
    field: t.special(t.variableName),
  },
})

export const LANGUAGES: Record<Exclude<CodeLanguage, 'text'>, Language> = { sql, json: json().language }

/** One set of classes for the editor and the read-only blocks; colours are in index.css. */
export const highlighter = tagHighlighter([
  { tag: t.keyword, class: 'tok-keyword' },
  { tag: t.special(t.string), class: 'tok-topic' },
  { tag: t.string, class: 'tok-string' },
  { tag: t.number, class: 'tok-number' },
  { tag: [t.bool, t.null, t.atom], class: 'tok-atom' },
  { tag: t.function(t.variableName), class: 'tok-fn' },
  { tag: t.special(t.variableName), class: 'tok-field' },
  { tag: t.propertyName, class: 'tok-key' },
  { tag: t.operator, class: 'tok-operator' },
  { tag: [t.punctuation, t.separator, t.bracket], class: 'tok-punctuation' },
])

export type Piece = { text: string; className: string }

/** The highlighted source, split into lines. */
export function highlight(code: string, language: CodeLanguage): Piece[][] {
  if (language === 'text') return code.split('\n').map((text) => [{ text, className: '' }])
  const lines: Piece[][] = [[]]
  highlightCode(
    code,
    LANGUAGES[language].parser.parse(code),
    highlighter,
    (text, className) => lines[lines.length - 1].push({ text, className }),
    () => lines.push([]),
  )
  return lines
}

/**
 * Indents valid JSON and leaves every value as written (no number rounding, no
 * dropped duplicate keys). Anything else comes back unchanged.
 */
export function formatJson(source: string) {
  try {
    JSON.parse(source)
  } catch {
    return source
  }
  const parts = source.match(/"(?:[^"\\]|\\.)*"|[{}[\],:]|[^\s{}[\],:"]+/g) ?? []
  let out = ''
  let depth = 0
  const line = () => `\n${'  '.repeat(depth)}`
  parts.forEach((part, i) => {
    if (part === '{' || part === '[') {
      depth++
      out += part
      if (parts[i + 1] !== '}' && parts[i + 1] !== ']') out += line()
    } else if (part === '}' || part === ']') {
      depth--
      if (parts[i - 1] !== '{' && parts[i - 1] !== '[') out += line()
      out += part
    } else out += part === ',' ? `,${line()}` : part === ':' ? ': ' : part
  })
  return out
}
