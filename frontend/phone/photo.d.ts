export interface FallbackPhotoPromptResult {
  prompt: string
  refused: boolean
}

export function stripThinkingTags(raw: unknown): string
export function sanitizeAiReply(raw: unknown, options?: { stripLegacyPhoto?: boolean }): string
export function extractFallbackPhotoPrompt(raw: unknown): FallbackPhotoPromptResult
export function preparePhotoTurn(
  chatID: string,
  messageID: string,
  text: unknown,
  config: Record<string, unknown>,
  submit: (chatID: string, payload: Record<string, unknown>) => Promise<unknown>,
  alertUser: (message: string) => void,
  options?: { getReferenceImages?: (chatID: string, prompt?: string) => string[] },
): {
  instruction: string
  read: (raw: unknown) => unknown
  needsPromptFallback: () => boolean
  fallbackContext: () => { userMessage: string; assistantReply: string }
  acceptFallback: (raw: unknown) => boolean
  sendWithFallback: (fallbackMessages: unknown[]) => Promise<void>
  send: () => Promise<void>
}
