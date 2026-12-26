import { describe, expect, it } from 'vitest'
import {
  INTERNAL_DOCS_URL,
  isExternalDocsUrl,
  resolveDocsUrl,
  resolveSubsiteDocsUrl,
  sanitizeSubsiteDocUrl,
} from '../docsUrl'

describe('documentation URL selection', () => {
  it('falls back to local docs without a configured URL', () => {
    expect(resolveDocsUrl('')).toBe(INTERNAL_DOCS_URL)
    expect(resolveDocsUrl(undefined)).toBe(INTERNAL_DOCS_URL)
  })
  it('retains valid configured external and local URLs', () => {
    expect(resolveDocsUrl('https://docs.example.test/guide')).toBe('https://docs.example.test/guide')
    expect(resolveDocsUrl('/guide?page=start')).toBe('/guide?page=start')
  })
  it('distinguishes external http(s) docs URLs from internal SPA docs paths', () => {
    expect(isExternalDocsUrl('https://docs.example.test/guide')).toBe(true)
    expect(isExternalDocsUrl('http://docs.example.test/guide')).toBe(true)
    expect(isExternalDocsUrl('/docs?page=quick-start')).toBe(false)
    expect(isExternalDocsUrl('')).toBe(false)
  })
  it('cannot turn a docs link into executable or protocol-relative content', () => {
    for (const value of ['javascript:alert(1)', 'data:text/html,<script>', '//evil.example.test/docs']) {
      expect(resolveDocsUrl(value)).toBe(INTERNAL_DOCS_URL)
    }
  })
  it('validates subsite doc URLs strictly to https:// or single-slash relative paths', () => {
    expect(sanitizeSubsiteDocUrl('https://docs.partner.example.test/guide')).toBe('https://docs.partner.example.test/guide')
    expect(sanitizeSubsiteDocUrl('/docs?page=claude-code')).toBe('/docs?page=claude-code')
    expect(resolveSubsiteDocsUrl('https://docs.partner.example.test/guide')).toBe('https://docs.partner.example.test/guide')
    expect(resolveSubsiteDocsUrl('/docs?page=claude-code')).toBe('/docs?page=claude-code')
    expect(resolveSubsiteDocsUrl('')).toBe(INTERNAL_DOCS_URL)

    for (const invalid of [
      'http://docs.partner.example.test/insecure',
      'javascript:alert(1)',
      'vbscript:msgbox(1)',
      'data:text/html,<script>alert(1)</script>',
      '//evil.example.test/docs',
      '/\\evil.example.test/docs',
      '/docs?next=javascript:alert(1)',
      'https://user:pass@docs.partner.example.test/guide',
      'https://docs.partner.example.test/logo.svg',
      `https://docs.partner.example.test/${'a'.repeat(512)}`,
    ]) {
      expect(sanitizeSubsiteDocUrl(invalid)).toBe('')
      expect(resolveSubsiteDocsUrl(invalid)).toBe(INTERNAL_DOCS_URL)
    }
  })
})
