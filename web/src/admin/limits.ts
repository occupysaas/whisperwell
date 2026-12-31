const units = [['day', 86_400], ['hour', 3600], ['minute', 60], ['second', 1]] as const

/** A time limit in words, in the largest unit that fits it: 2 days, 90 minutes. */
export function limitName(seconds: number, locale: string) {
  // Weeks are the only larger one that people say, and only for whole ones.
  const [unit, size] = seconds % 604_800 === 0 ? ['week', 604_800] as const : units.find(([, size]) => seconds % size === 0)!
  return new Intl.NumberFormat(locale, { style: 'unit', unit, unitDisplay: 'long' }).format(seconds / size)
}

/** The limits to choose from. One that a program has set is there too. */
export function limitsWith(now: unknown) {
  const usual = [120, 600, 3600, 86_400, 604_800]
  return typeof now === 'number' && !usual.includes(now) ? [...usual, now].sort((a, b) => a - b) : usual
}
