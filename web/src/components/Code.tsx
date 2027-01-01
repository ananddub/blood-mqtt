import { acceptCompletion, autocompletion, clearSnippet, closeCompletion, completionStatus, hasNextSnippetField, hasPrevSnippetField } from '@codemirror/autocomplete'
import { defaultKeymap, history, historyKeymap } from '@codemirror/commands'
import { syntaxHighlighting } from '@codemirror/language'
import { EditorState } from '@codemirror/state'
import { drawSelection, EditorView, highlightActiveLine, highlightActiveLineGutter, keymap, lineNumbers, placeholder as hint } from '@codemirror/view'
import { Check, Copy } from 'lucide-react'
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { highlight, highlighter, LANGUAGES, type CodeLanguage } from '@/lib/code'
import { sqlCompletions } from '@/lib/sqlCompletions'
import { cn } from '@/lib/utils'

const NAMES = { sql: 'SQL', json: 'JSON', text: 'Text' }
const ACTION = 'flex h-6 shrink-0 items-center gap-1 rounded-md px-1.5 text-[11px] font-medium text-muted-foreground transition-colors duration-150 hover:bg-muted hover:text-foreground'

export function CopyButton({ text, className }: { text: string; className?: string }) {
  const [copied, setCopied] = useState(false)
  useEffect(() => {
    if (!copied) return
    const timer = setTimeout(() => setCopied(false), 1500)
    return () => clearTimeout(timer)
  }, [copied])
  const copy = async (button: HTMLButtonElement) => {
    try {
      await navigator.clipboard.writeText(text)
    } catch {
      // Plain HTTP has no clipboard API. The helper stays next to the button so a sheet keeps focus.
      const area = document.createElement('textarea')
      area.value = text
      button.after(area)
      area.select()
      const done = document.execCommand('copy')
      area.remove()
      button.focus()
      if (!done) return
    }
    setCopied(true)
  }
  return (
    <button type="button" aria-label="Copy" title="Copy" className={cn(ACTION, copied && 'text-primary', className)} onClick={(e) => { e.stopPropagation(); copy(e.currentTarget) }}>
      {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
    </button>
  )
}

function Frame({ title, actions, className, children }: { title: ReactNode; actions: ReactNode; className?: string; children: ReactNode }) {
  return (
    <div className={cn('flex min-w-0 flex-col overflow-hidden rounded-lg border border-input bg-background', className)}>
      <div className="flex h-8 shrink-0 items-center justify-between gap-2 border-b border-border bg-card pr-1.5 pl-3">
        <span className="truncate text-xs font-medium">{title}</span>
        <span className="flex items-center gap-1">{actions}</span>
      </div>
      {children}
    </div>
  )
}

const theme = EditorView.theme(
  {
    '&': { fontSize: '12px', backgroundColor: 'transparent', color: 'var(--color-foreground)' },
    '&.cm-focused': { outline: 'none' },
    '.cm-scroller': { fontFamily: 'var(--font-mono)', lineHeight: '20px' },
    '.cm-content': { padding: '8px 0', caretColor: 'var(--color-primary)' },
    '.cm-content:focus-visible': { outline: 'none' },
    '.cm-line': { padding: '0 12px 0 8px' },
    '.cm-gutters': { backgroundColor: 'transparent', border: 'none', color: 'rgb(255 255 255 / 0.25)' },
    '.cm-lineNumbers .cm-gutterElement': { minWidth: '2.5rem', padding: '0 4px 0 8px' },
    '.cm-activeLine': { backgroundColor: 'rgb(255 255 255 / 0.035)' },
    '.cm-activeLineGutter': { backgroundColor: 'transparent', color: 'var(--color-primary)' },
    '.cm-cursor': { borderLeftColor: 'var(--color-primary)', borderLeftWidth: '2px' },
    '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground': { backgroundColor: 'rgb(16 185 129 / 0.25)' },
    '.cm-placeholder': { color: 'rgb(255 255 255 / 0.3)' },
  },
  { dark: true },
)

const popupTheme = EditorView.theme(
  {
    '.cm-tooltip': { backgroundColor: '#111113', border: '1px solid var(--color-input)', borderRadius: '10px', color: 'var(--color-foreground)', boxShadow: '0 12px 28px -6px rgb(0 0 0 / 0.6)', zIndex: '60' },
    '.cm-tooltip.cm-tooltip-autocomplete > ul': { fontFamily: 'var(--font-mono)', fontSize: '12px', minWidth: 'min(300px, calc(100vw - 48px))', maxWidth: 'min(420px, calc(100vw - 48px))', maxHeight: '15rem', padding: '4px' },
    '.cm-tooltip.cm-tooltip-autocomplete > ul > li': { display: 'flex', alignItems: 'center', gap: '8px', padding: '3px 6px', borderRadius: '6px', lineHeight: '20px' },
    '.cm-tooltip.cm-tooltip-autocomplete > ul > li[aria-selected]': { backgroundColor: 'rgb(16 185 129 / 0.18)', color: 'var(--color-foreground)', boxShadow: 'inset 2px 0 0 #10b981' },
    '.cm-completionIcon': { display: 'flex', flexShrink: '0', alignItems: 'center', justifyContent: 'center', width: '16px', height: '16px', padding: '0', borderRadius: '4px', fontSize: '10px', fontWeight: '700', opacity: '1' },
    '.cm-completionIcon-keyword': { color: '#34d399', backgroundColor: 'rgb(52 211 153 / 0.14)', '&:after': { content: "'K'" } },
    '.cm-completionIcon-variable': { color: '#5eead4', backgroundColor: 'rgb(94 234 212 / 0.14)', '&:after': { content: "'V'" } },
    '.cm-completionIcon-function': { color: '#7dd3fc', backgroundColor: 'rgb(125 211 252 / 0.14)', '&:after': { content: "'F'" } },
    '.cm-completionIcon-class': { color: '#c4b5fd', backgroundColor: 'rgb(196 181 253 / 0.14)', '&:after': { content: "'W'" } },
    '.cm-completionLabel': { whiteSpace: 'nowrap' },
    '.cm-completionMatchedText': { color: '#10b981', textDecoration: 'none', fontWeight: '700' },
    '.cm-completionDetail': { marginLeft: 'auto', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', fontStyle: 'normal', fontSize: '11px', color: 'var(--color-muted-foreground)' },
    '.cm-tooltip.cm-completionInfo': { padding: '6px 10px', maxWidth: 'min(260px, calc(100vw - 48px))', fontSize: '11px', lineHeight: '16px', color: 'var(--color-muted-foreground)' },
    '.cm-snippetField': { backgroundColor: 'rgb(16 185 129 / 0.16)', borderRadius: '2px' },
  },
  { dark: true },
)

const sqlAssist = [
  autocompletion({ override: [sqlCompletions] }),
  // Tab accepts while the list is open, and otherwise still moves focus.
  keymap.of([{ key: 'Tab', run: acceptCompletion }]),
  popupTheme,
]

/** A CodeMirror editor, so the caret and the colours can never drift apart. */
export function CodeEditor({ label, value, onChange, language, rows = 5, placeholder = '', actions }: {
  label: string
  value: string
  onChange: (value: string) => void
  language: CodeLanguage
  /** Height when empty, in lines. */
  rows?: number
  placeholder?: string
  actions?: ReactNode
}) {
  const host = useRef<HTMLDivElement>(null)
  const view = useRef<EditorView>(null)
  const latest = useRef({ value, onChange })
  latest.current = { value, onChange }

  useEffect(() => {
    const editor = new EditorView({
      parent: host.current!,
      state: EditorState.create({
        doc: latest.current.value,
        extensions: [
          lineNumbers(),
          history(),
          drawSelection(),
          highlightActiveLine(),
          highlightActiveLineGutter(),
          keymap.of([...defaultKeymap, ...historyKeymap]),
          EditorView.lineWrapping,
          language === 'text' ? [] : [LANGUAGES[language], syntaxHighlighting(highlighter)],
          theme,
          language === 'sql' ? sqlAssist : [],
          EditorView.theme({ '.cm-content, .cm-gutter': { minHeight: `${rows * 20 + 16}px` } }),
          hint(placeholder),
          EditorView.contentAttributes.of({ 'aria-label': label, spellcheck: 'false' }),
          EditorView.updateListener.of((update) => {
            if (update.docChanged) latest.current.onChange(update.state.doc.toString())
          }),
        ],
      }),
    })
    view.current = editor
    // Escape closes the list or leaves the snippet first. This runs before the sheet's own handler, which would close the form.
    const escape = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || !editor.hasFocus) return
      const open = completionStatus(editor.state) === 'active'
      if (!open && !hasNextSnippetField(editor.state) && !hasPrevSnippetField(editor.state)) return
      e.preventDefault()
      e.stopImmediatePropagation()
      if (open) closeCompletion(editor)
      else clearSnippet(editor)
    }
    window.addEventListener('keydown', escape, true)
    return () => {
      window.removeEventListener('keydown', escape, true)
      editor.destroy()
    }
  }, [label, language, rows, placeholder])

  // Changes made outside the editor (a template, Format) stay undoable.
  useEffect(() => {
    const editor = view.current
    if (editor && editor.state.doc.toString() !== value) editor.dispatch({ changes: { from: 0, to: editor.state.doc.length, insert: value } })
  }, [value])

  return (
    <Frame
      className="focus-within:border-primary focus-within:ring-2 focus-within:ring-primary/30"
      title={label}
      actions={<><span className="mr-1 text-[10px] text-muted-foreground">{NAMES[language]}</span>{actions}<CopyButton text={value} /></>}
    >
      <div ref={host} className="min-w-0" />
    </Frame>
  )
}

const spans = (line: { text: string; className: string }[]) => line.map((p, i) => <span key={i} className={p.className}>{p.text}</span>)

/** Read-only highlighted source with line numbers; long lines wrap. */
export function CodeBlock({ code, language, title, label, copy = true, className }: {
  code: string
  language: CodeLanguage
  title?: ReactNode
  /** Names the block for screen readers. */
  label: string
  copy?: boolean
  className?: string
}) {
  const lines = useMemo(() => highlight(code, language), [code, language])
  const body = (
    <pre aria-label={label} className="overflow-auto py-2 font-mono text-xs leading-5">
      <code className="block">
        {lines.map((line, i) => (
          <span key={i} className="grid grid-cols-[2.5rem_minmax(0,1fr)]">
            <span aria-hidden className="pr-2 text-right text-foreground/25 select-none">{i + 1}</span>
            <span className="pr-3 pl-1 whitespace-pre-wrap [overflow-wrap:anywhere]">{line.length ? spans(line) : ' '}</span>
          </span>
        ))}
      </code>
    </pre>
  )
  if (title) return <Frame className={className} title={title} actions={copy && <CopyButton text={code} />}>{body}</Frame>
  return <div className={cn('min-w-0 overflow-hidden rounded-lg border border-border bg-background', className)}>{body}</div>
}

/** One highlighted line, cut off with an ellipsis, for table cells. */
export function InlineCode({ code, language, className }: { code: string; language: CodeLanguage; className?: string }) {
  const line = useMemo(() => highlight(code.replace(/\s+/g, ' ').trim().slice(0, 400), language)[0], [code, language])
  return <code title={code} className={cn('block truncate font-mono text-xs', className)}>{spans(line)}</code>
}
