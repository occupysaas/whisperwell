// Integer categories in the same order as internal/mail/text.go.
export function pluralRule(code) {
  const rules = new Intl.PluralRules(code)
  const forms = [...new Set([1, 2, 3, 5, 0, 11, 100].map(n => rules.select(n)))]
  function select(n) {
    const index = forms.indexOf(rules.select(n))
    return index < 0 ? forms.length - 1 : index
  }
  return Object.assign(select, { forms })
}
