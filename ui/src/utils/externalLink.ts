export function safeExternalLink(raw?: string, base?: string): string {
  const value = raw?.trim();
  if (!value) {
    return "";
  }

  try {
    const parsed = new URL(value, base);
    return parsed.protocol === "http:" || parsed.protocol === "https:" ? parsed.toString() : "";
  } catch {
    return "";
  }
}
