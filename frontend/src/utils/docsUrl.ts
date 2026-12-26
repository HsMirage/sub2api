import {
  hasUnsafeControlOrBackslash,
  isForbiddenSvgUrl,
  sanitizeHttpsUrl,
  sanitizeInternalRedirectPath,
  sanitizeUrl,
} from '@/utils/url'

export const INTERNAL_DOCS_URL = '/docs?page=quick-start'
export const SUBSITE_MAX_DOC_URL_LENGTH = 512

const FORBIDDEN_DOC_SCHEME_RE = /(?:javascript|vbscript|data):/i

function decodeDocCandidate(raw: string): string {
  let current = raw
  for (let i = 0; i < 4; i += 1) {
    try {
      const next = decodeURIComponent(current)
      if (next === current) break
      current = next
    } catch {
      break
    }
  }
  return current
}

/**
 * Validate a subsite documentation URL (empty clears to fallback internal docs).
 * Allows either a strict site-relative path (starting with single `/`) or a
 * public `https://` URL (no `http://`, executable schemes, control chars,
 * backslashes, angle brackets, SVG URLs, or credentials).
 */
export function sanitizeSubsiteDocUrl(value: string | null | undefined): string {
  if (typeof value !== 'string') return ''
  if (hasUnsafeControlOrBackslash(value)) return ''
  const trimmed = value.trim()
  if (!trimmed || trimmed.length > SUBSITE_MAX_DOC_URL_LENGTH) return ''
  if (/[\s<>\\]/.test(trimmed)) return ''
  const decoded = decodeDocCandidate(trimmed)
  if (hasUnsafeControlOrBackslash(decoded) || /[<>\\]/.test(decoded)) return ''
  if (FORBIDDEN_DOC_SCHEME_RE.test(trimmed.replace(/\s+/g, '')) || FORBIDDEN_DOC_SCHEME_RE.test(decoded.replace(/\s+/g, ''))) {
    return ''
  }
  if (trimmed.startsWith('/')) {
    if (trimmed.startsWith('//') || trimmed.includes('://')) return ''
    return sanitizeInternalRedirectPath(trimmed, '')
  }
  if (!/^https:\/\//i.test(trimmed)) return ''
  if (isForbiddenSvgUrl(trimmed)) return ''
  return sanitizeHttpsUrl(trimmed)
}

/** True when the resolved docs target points to an external http(s) site. */
export function isExternalDocsUrl(value: string | null | undefined): boolean {
  return /^https?:\/\//i.test((value || '').trim())
}

/** Keep an operator's valid external docs URL; otherwise open this site's docs. */
export function resolveDocsUrl(value: string | null | undefined): string {
  return sanitizeUrl(value || '', { allowRelative: true }) || INTERNAL_DOCS_URL
}

/** Keep a subsite's valid https:// or relative docs URL; otherwise open this subsite's built-in docs. */
export function resolveSubsiteDocsUrl(value: string | null | undefined): string {
  return sanitizeSubsiteDocUrl(value) || INTERNAL_DOCS_URL
}
