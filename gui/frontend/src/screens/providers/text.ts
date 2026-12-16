/** «1 модель», «3 модели», «12 моделей». */
export function modelsCount(n: number): string {
  const last = n % 10;
  const lastTwo = n % 100;
  if (last === 1 && lastTwo !== 11) return `${n} модель`;
  if (last >= 2 && last <= 4 && (lastTwo < 12 || lastTwo > 14)) return `${n} модели`;
  return `${n} моделей`;
}

/** The address other programs use; 127.0.0.1 because serve does not listen on ::1. */
export function gatewayAddress(port: number): string {
  return `http://127.0.0.1:${port}/v1`;
}

/** «127.0.0.1:11434» of a base URL, as figure 9 shows a local provider. */
export function hostOf(baseUrl: string): string {
  try {
    return new URL(baseUrl).host;
  } catch {
    return baseUrl;
  }
}

/** The clipboard API needs a secure context, which the WebView of wails:// may not be. */
export async function copyText(text: string): Promise<void> {
  if (navigator.clipboard) {
    try {
      await navigator.clipboard.writeText(text);
      return;
    } catch {
      // fall through to the old way
    }
  }
  const area = document.createElement("textarea");
  area.value = text;
  area.style.position = "fixed";
  area.style.opacity = "0";
  document.body.append(area);
  area.select();
  document.execCommand("copy");
  area.remove();
}
