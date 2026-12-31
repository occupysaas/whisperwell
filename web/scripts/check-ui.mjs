// Keeps pages on the shared components (docs/agents.md). Outside src/ui/, it
// refuses hand-aligned rows, raw controls, browser dialogs and classes that
// name left or right, which would be wrong in Hebrew. It also refuses forms
// that create or edit something in the page and not in a dialog.
// Usage: check-ui.mjs [source directory]
import { globSync, readFileSync } from 'node:fs'
import { join, relative, sep } from 'node:path'
import { fileURLToPath } from 'node:url'
import { parse } from 'vue/compiler-sfc'

const src = process.argv[2] ?? fileURLToPath(new URL('../src', import.meta.url))
const direction = [/(?<![\w-])-?(?:ml|mr|pl|pr|left|right|border-[lr]|rounded-[lr]|scroll-m[lr])-(?:\d|\[|auto|px|full)/, 'use the start and end classes (ms-, pe-, start-) so the layout works right to left']
const pagesOnly = [
  [/(?<![\w-])(?:items|self|place-items|content)-(?:end|baseline)(?![\w-])|(?:align-(?:items|self)|place-items):\s*(?:flex-)?(?:end|baseline)/, 'use FormRow with FormField and FormActions to line up inputs and buttons'],
  [/<(?:input|select|textarea)(?![\w-])/, 'use TextInput, SelectInput, TextArea or RichTextEditor, or add a control to src/ui/'],
  [/<button(?![\w-])/, 'use AppButton or IconButton, or add a control to src/ui/'],
  [/<dialog(?![\w-])/, 'use AppDialog'],
  [/(?<![\w.$])(?:window\.)?(?:alert|confirm|prompt)\(/, 'use AppDialog'],
]

// Forms that don't stand in a dialog, by file, with the reason. Everything else
// that creates or edits opens a dialog.
const inPage = {
  'pages/ForgottenPasswordPage.vue': 'only asks for an email',
  'pages/JoinPage.vue': 'accepts an invitation, before anyone is signed in',
  'pages/SignInPage.vue': 'signs in',
  'notifications/AlertWords.vue': 'one short field for a list, inside the account dialog',
  'writing/ComposeBox.vue': 'writes messages, below what it answers',
  'writing/EditBox.vue': 'changes a message where it stands',
  'search/SearchPage.vue': 'searches, and creates or edits nothing',
  'people/ProfileForm.vue': 'stands in the dialog of PersonCard',
  'people/PasswordForm.vue': 'stands alone after a link, and otherwise in the dialog of ChangePassword',
}

const problems = []
// Only direct siblings with an explicit layout. The browser checks slots,
// wrappers and classes chosen at run time.
function checkRows(name, node) {
  const classes = node.props?.find(p => p.name === 'class')?.value?.content ?? ''
  const across = /(?:^|[\s:])(?:inline-)?flex(?:\s|$)/.test(classes) && !/\bflex-col\b/.test(classes)
    || /\bflex-row\b|\bgrid-cols-(?:[2-9]|\d{2}|\[)/.test(classes)
  const children = node.children.filter(c => c.tag)
  if (across && node.tag !== 'FormRow') {
    const fields = children.filter(c => /^(FormField|TextInput|SelectInput|DateTimeInput)$/.test(c.tag))
    if (fields.length && (fields.length > 1 || children.some(c => /^(AppButton|IconButton|FileButton|FormActions|ChoiceMenu|CheckBox)$/.test(c.tag)))) {
      problems.push(`${name}:${node.loc.start.line}: use FormRow with FormField and FormActions to line up inputs and buttons`)
    }
  }
  for (const child of children) checkRows(name, child)
}

/** Whether a button saves or creates, by its usual words. */
const saves = node => node.tag === 'AppButton' && /\bt\('action\.(?:save|create)'\)/.test(node.loc.source)
/** Forms outside dialogs, and buttons that save without a form. */
function findForms(name, node, found) {
  for (const child of node.children?.filter(c => c.tag) ?? []) {
    if (child.tag === 'AppDialog') continue
    if (child.tag === 'form' || saves(child)) found.push([child, 'put a form that creates or edits in an AppDialog. If it creates or edits nothing, add the file and the reason to inPage in check-ui.mjs'])
    else if (child.tag === 'InlineEdit') found.push([child, 'edit in an AppDialog'])
    else findForms(name, child, found)
  }
  return found
}
const used = new Set()

for (const file of globSync(join(src, '**/*.{vue,css}'))) {
  const name = relative(src, file)
  const rules = name.startsWith(`ui${sep}`) ? [direction] : [direction, ...pagesOnly]
  const source = readFileSync(file, 'utf8')
  if (file.endsWith('.vue') && !name.startsWith(`ui${sep}`)) {
    const root = parse(source).descriptor.template?.ast
    if (root) {
      checkRows(name, root)
      const key = name.split(sep).join('/')
      const found = findForms(name, root, [])
      if (found.length) used.add(key)
      for (const [node, advice] of key in inPage ? [] : found) problems.push(`${name}:${node.loc.start.line}: ${advice}`)
    }
  }
  source.split('\n').forEach((line, i) => {
    for (const [pattern, advice] of rules) if (pattern.test(line)) problems.push(`${name}:${i + 1}: ${advice}\n    ${line.trim()}`)
  })
}
// An exception that nothing needs any more would let a new form through.
if (!process.argv[2]) for (const key of Object.keys(inPage)) if (!used.has(key)) problems.push(`${key}: has no form in the page any more. Remove it from inPage in check-ui.mjs`)
if (problems.length > 0) {
  console.error(problems.join('\n'))
  process.exit(1)
}
console.log('Pages use the shared components.')
