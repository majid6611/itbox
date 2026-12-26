// A finished transcript is announced in chat as this path on our own site.
export function transcriptPath(content: string): string | null {
  return /^\/portal\/transcripts\/\d+$/.test(content.trim()) ? content.trim() : null
}
