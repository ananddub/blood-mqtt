import { Play } from 'lucide-react'
import { useState } from 'react'
import { CodeBlock, CodeEditor } from '@/components/Code'
import { Button } from '@/components/ui/button'
import { DotLabel } from '@/components/ui/dot-label'
import { Field } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { api, type RuleTest } from '@/lib/api'
import { formatJson } from '@/lib/code'

export type Sample = { topic: string; payload: string; clientid: string; username: string }

export function RuleTester({ sql, schema, sample, onChange }: { sql: string; schema?: string; sample: Sample; onChange: (next: Sample) => void }) {
  // An answer only stands for the input it was given, so an edit hides it.
  const input = JSON.stringify({ ...sample, sql, schema })
  const [answer, setAnswer] = useState<{ input: string; result?: RuleTest; failure?: string }>()
  const [busy, setBusy] = useState(false)
  const run = async () => {
    setBusy(true)
    setAnswer(undefined)
    try {
      setAnswer({ input, result: await api.testRule({ ...sample, sql, schema }) })
    } catch (e) {
      setAnswer({ input, failure: e instanceof Error ? e.message : String(e) })
    }
    setBusy(false)
  }
  const { result, failure } = answer?.input === input ? answer : {}
  const field = (key: 'topic' | 'clientid' | 'username', label: string) => (
    <Field label={label}>
      {(id) => <Input id={id} className="font-mono text-xs" value={sample[key]} onChange={(e) => onChange({ ...sample, [key]: e.target.value })} />}
    </Field>
  )
  return (
    <section aria-label="SQL tester" className="flex flex-col gap-3 rounded-xl border border-border bg-card/40 p-3">
      <h3 className="text-xs font-semibold">SQL tester</h3>
      {field('topic', 'Sample topic')}
      <CodeEditor
        label="Sample payload"
        language="json"
        rows={3}
        value={sample.payload}
        onChange={(payload) => onChange({ ...sample, payload })}
        actions={<button type="button" className="rounded-md px-1.5 text-[11px] font-medium text-muted-foreground hover:text-foreground" onClick={() => onChange({ ...sample, payload: formatJson(sample.payload) })}>Format</button>}
      />
      <div className="grid grid-cols-2 gap-3">{field('clientid', 'Client ID')}{field('username', 'Username')}</div>
      <Button variant="outline" className="h-9" disabled={busy} onClick={run}><Play />Test SQL</Button>
      {failure && (
        <div role="alert" className="rounded-lg border border-danger/40 bg-danger/5 px-3 py-2">
          <DotLabel tone="danger">Error</DotLabel>
          <p className="mt-1 font-mono text-xs text-danger [overflow-wrap:anywhere]">{failure}</p>
        </div>
      )}
      {result && (
        <div className="flex flex-col gap-2">
          <div role="status" className="flex flex-col gap-1 text-[11px] text-muted-foreground">
            <DotLabel tone={result.matched ? 'success' : 'warning'}>{result.matched ? 'Matched' : 'No match'}</DotLabel>
            {(result.matched ? result.note : result.reason) && <span className="[overflow-wrap:anywhere]">{result.matched ? result.note : result.reason}</span>}
          </div>
          {result.matched && <CodeBlock title="Output" label="Rule output" language="json" code={JSON.stringify(result.outputs ?? result.output, null, 2)} />}
        </div>
      )}
    </section>
  )
}
