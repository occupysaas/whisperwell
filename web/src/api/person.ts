let person = 0

/** From now on, requests are for this person. The server refuses them if someone
 * else signed in meanwhile, in another tab. */
export const sendFor = (id: number | undefined) => (person = id ?? 0)
export const personHeader = (): Record<string, string> => (person ? { 'Whisperwell-Person': String(person) } : {})
