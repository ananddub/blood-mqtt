import { snippetCompletion, type Completion, type CompletionContext, type CompletionResult } from '@codemirror/autocomplete'

const keyword = (label: string, info: string): Completion => ({ label, info, type: 'keyword', detail: 'keyword', boost: 2 })
const field = (label: string, detail: string, info: string): Completion => ({ label, detail, info, type: 'variable', boost: 3 })
/** `args` is what the popup shows; `insert` is the snippet, with a Tab stop in each `${…}`. */
const call = (label: string, args: string, info: string, insert: string, type = 'function'): Completion => snippetCompletion(insert, { label, detail: `(${args})`, info, type })
/** A function whose arguments are all required. */
const fn = (label: string, args: string, info: string) => call(label, args, info, `${label}(${args ? args.split(', ').map((a) => `\${${a}}`).join(', ') : ''})`)

const OPTIONS: Completion[] = [
  keyword('SELECT', 'Pick the fields of the output message.'),
  keyword('FROM', 'The topic filters the rule listens to, in double quotes.'),
  keyword('WHERE', 'Keep only messages for which this is true.'),
  keyword('GROUP BY', 'Group the messages of a window.'),
  keyword('FOREACH', 'Give one output for each item of an array.'),
  keyword('DO', 'The fields FOREACH selects from each item.'),
  keyword('INCASE', 'Keep only the items for which this is true.'),
  keyword('CASE', 'Start a conditional value.'),
  keyword('WHEN', 'A condition of CASE.'),
  keyword('THEN', 'The value when WHEN is true.'),
  keyword('ELSE', 'The value when no WHEN is true.'),
  keyword('END', 'Close a CASE.'),
  keyword('AS', 'Name a field or a FOREACH item.'),
  keyword('AND', 'Both are true.'),
  keyword('OR', 'Either is true.'),
  keyword('NOT', 'Negate a condition.'),
  keyword('IN', 'Is one of a list of values.'),
  keyword('NOT IN', 'Is none of a list of values.'),
  keyword('IS NULL', 'The value is missing.'),
  keyword('IS NOT NULL', 'The value is present.'),
  keyword('LIKE', 'Matches a pattern with % and _.'),
  keyword('NOT LIKE', 'Does not match the pattern.'),
  keyword('BETWEEN', 'Within two values, both included.'),

  field('payload', 'object', 'The message body; reach into JSON with payload.name.'),
  field('topic', 'string', 'The topic the message was published to.'),
  field('clientid', 'string', 'The publishing client.'),
  field('username', 'string', 'The user of the publishing client.'),
  field('qos', 'number', 'Quality of service: 0, 1 or 2.'),
  field('timestamp', 'number', 'Time of the message, in Unix milliseconds.'),

  call('TumblingWindow', 'unit, length', 'Back-to-back time windows. Units: ms, ss, mi, hh.', 'TumblingWindow(${1:ss}, ${2:10})', 'class'),
  call('SlidingWindow', 'unit, length, step', 'Overlapping windows that fire every step.', 'SlidingWindow(${1:ss}, ${2:10}, ${3:5})', 'class'),
  call('CountWindow', 'count', 'A window of a fixed number of messages.', 'CountWindow(${1:100})', 'class'),
  call('COUNT', '*', 'Aggregate: messages in the window.', 'COUNT(*)'),
  fn('SUM', 'value', 'Aggregate: total over the window.'),
  fn('AVG', 'value', 'Aggregate: mean over the window.'),
  fn('MIN', 'value', 'Aggregate: smallest value in the window.'),
  fn('MAX', 'value', 'Aggregate: largest value in the window.'),
  fn('FIRST', 'value', 'Aggregate: value of the first message in the window.'),
  fn('LAST', 'value', 'Aggregate: value of the last message in the window.'),

  fn('upper', 'string', 'Upper case.'),
  fn('lower', 'string', 'Lower case.'),
  fn('trim', 'string', 'Remove surrounding space.'),
  fn('contains', 'string, substring', 'Whether the string has the substring.'),
  fn('startswith', 'string, prefix', 'Whether the string starts with the prefix.'),
  fn('endswith', 'string, suffix', 'Whether the string ends with the suffix.'),
  fn('split', 'string, separator', 'Cut a string into an array.'),
  call('substr', 'string, start, length?', 'Part of a string; start counts from 0.', 'substr(${string}, ${start})'),
  call('concat', 'value, …', 'Join values into one string.', 'concat(${a}, ${b})'),
  call('join', 'separator?, array', 'Join the items of an array into a string.', "join('${,}', ${array})"),
  fn('replace', 'string, find, with', 'Replace every occurrence.'),
  fn('strlen', 'string', 'Number of characters.'),
  fn('len', 'value', 'Length of a string, array or map.'),
  call('sprintf', 'format, …', 'Format with %s, %d, %.2f and friends.', "sprintf('${%s}', ${value})"),

  fn('abs', 'number', 'Absolute value.'),
  fn('round', 'number', 'Nearest whole number.'),
  fn('floor', 'number', 'Round down.'),
  fn('ceil', 'number', 'Round up.'),
  fn('int', 'value', 'To a whole number.'),
  fn('float', 'value', 'To a number.'),
  fn('str', 'value', 'To a string.'),
  fn('bool', 'value', "True for true, 'true' and 1."),
  call('coalesce', 'value, …', 'The first value that is not null.', 'coalesce(${value}, ${fallback})'),

  fn('json_encode', 'value', 'Value to a JSON string.'),
  fn('json_decode', 'string', 'JSON string to a value.'),
  fn('topic_level', 'n', 'The n-th level of the topic, counting from 1.'),
  call('schema_check', 'name, value?', 'Whether the payload (or value) fits a registered schema.', "schema_check('${name}')"),
  call('schema_decode', 'name, value?', 'Decode the payload (or value) with a registered schema.', "schema_decode('${name}')"),

  fn('regex_match', 'string, pattern', 'Whether the pattern matches.'),
  fn('regex_replace', 'string, pattern, with', 'Replace matches; $1 is the first group.'),
  fn('regex_extract', 'string, pattern', 'The captured groups as an array.'),

  call('now_timestamp', 'unit?', "Current Unix time, in milliseconds unless a unit such as 'second' is given.", 'now_timestamp()'),
  call('now_rfc3339', 'unit?', 'Current time as RFC 3339 text.', 'now_rfc3339()'),
  call('format_date', 'unit, offset, format, timestamp?', 'Format a time, by default the current one.', "format_date('${second}', '${Z}', '${%Y-%m-%d}')"),
  call('date_to_unix_ts', 'unit, offset?, format, date', 'Read a date into Unix time.', "date_to_unix_ts('${second}', '${%Y-%m-%d}', ${date})"),
  fn('md5', 'value', 'MD5 as hex.'),
  fn('sha', 'value', 'SHA-1 as hex.'),
  fn('sha256', 'value', 'SHA-256 as hex.'),
  fn('base64_encode', 'value', 'Encode as base64.'),
  fn('base64_decode', 'string', 'Decode base64.'),
  fn('hex_encode', 'value', 'Encode as hex.'),
  fn('hex_decode', 'string', 'Decode hex.'),
  fn('uuid_v4', '', 'A random UUID.'),

  fn('is_null', 'value', 'Whether the value is null.'),
  fn('is_not_null', 'value', 'Whether the value is not null.'),
  fn('is_str', 'value', 'Whether it is a string.'),
  fn('is_num', 'value', 'Whether it is a number.'),
  fn('is_bool', 'value', 'Whether it is a boolean.'),
  fn('is_array', 'value', 'Whether it is an array.'),
  fn('is_map', 'value', 'Whether it is an object.'),
  fn('nth', 'n, array', 'The n-th item, counting from 1.'),
  fn('first', 'array', 'First item of an array.'),
  fn('last', 'array', 'Last item of an array.'),
  call('map_get', 'key, map, default?', 'Read a key such as a.b from an object.', "map_get('${key}', ${map})"),
  call('map_put', 'key, value, map', 'A copy of the object with the key set.', "map_put('${key}', ${value}, ${map})"),
]

// Words that are complete as typed: a popup there would only take the Enter meant for a new line.
const WHOLE = new Set(OPTIONS.filter((o) => o.type === 'keyword' || o.type === 'variable').map((o) => o.label.toLowerCase()))

export function sqlCompletions(context: CompletionContext): CompletionResult | null {
  const { state, pos, explicit } = context
  const before = state.sliceDoc(0, pos)
  // Nothing inside a string or topic, and an open quote is what is left once the closed ones are gone.
  if (/["']/.test(before.replace(/'[^']*'|"[^"]*"/g, ''))) return null
  const word = context.matchBefore(/[A-Za-z_]\w*/)
  if (!word && !explicit) return null
  const from = word?.from ?? pos
  // payload.… has names only the message knows; after AS comes a new name.
  if (/\.$/.test(before.slice(0, from))) return null
  if (!explicit && (/\bas\s+$/i.test(before.slice(0, from)) || WHOLE.has(word!.text.toLowerCase()))) return null
  // "GROUP B" or "IS NOT N" replaces the whole phrase, not just its last word.
  const phrase = context.matchBefore(/\b(?:group|not|is(?: not)?) \w*/i)
  if (phrase && OPTIONS.some((o) => o.label.toLowerCase().startsWith(phrase.text.toLowerCase()))) return { from: phrase.from, options: OPTIONS }
  return { from, options: OPTIONS }
}
