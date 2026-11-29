/** Letters, digits, underscore, dot and hyphen: what Docker allows in a volume or network name. */
const PLAIN_NAME = /^[a-zA-Z0-9][a-zA-Z0-9_.-]*$/
/** Same, plus the separators of an image reference (registry, path, tag, digest). */
const PLAIN_REFERENCE = /^[a-zA-Z0-9][a-zA-Z0-9_.\-/:@]*$/

const shortId = (id: string) => id.replace(/^sha256:/, '').slice(0, 12)

/** A name for a preview list: the name when it is plain text, else the short id (or `unnamed` without one). */
export function previewName(name: string, id?: string): string {
  if (PLAIN_NAME.test(name)) return name
  return id ? shortId(id) : 'unnamed'
}

/** The tags of an image as one line, or its short id when it has none or any tag is not plain. */
export function previewImageName(tags: readonly string[], id: string): string {
  return tags.length > 0 && tags.every((t) => PLAIN_REFERENCE.test(t)) ? tags.join(', ') : `<none> ${shortId(id)}`
}

/** Said under every prune list: the server prunes what is unused at confirm time, not this list. */
export const SNAPSHOT_NOTE =
  'This list is a snapshot of the list on screen when the dialog opened. The server removes whatever is unused when you confirm, so the result can differ if things changed.'
