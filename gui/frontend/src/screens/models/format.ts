const GiB = 1024 ** 3;

const oneDecimal = new Intl.NumberFormat("ru-RU", {
  minimumFractionDigits: 1,
  maximumFractionDigits: 1,
});

/** «4,7 ГБ» as figure 11 writes it (binary gigabytes, as Ollama counts). */
export function gb(bytes: number): string {
  return `${oneDecimal.format(bytes / GiB)} ГБ`;
}

export function gbNumber(bytes: number): string {
  return oneDecimal.format(bytes / GiB);
}

/** The memory the models may take: Ollama needs room for the system and the context too. */
export const MODEL_MEMORY_SHARE = 0.75;

export function wholeGb(bytes: number): number {
  return Math.floor(bytes / GiB);
}

/** «32k» for 32768, «128k» for both 128000 and 131072. */
export function contextLabel(tokens: number): string {
  const k = tokens % 1024 === 0 ? tokens / 1024 : Math.round(tokens / 1000);
  return `${k}k`;
}

/** «Qwen/Qwen2.5-Coder-7B-Instruct-GGUF» → «Qwen2.5-Coder-7B-Instruct». */
export function modelName(hfRepo: string): string {
  const name = hfRepo.slice(hfRepo.lastIndexOf("/") + 1);
  return name.replace(/[-_.]gguf$/i, "");
}

/** Q4_K_M is what Ollama itself picks by default; otherwise the first the repo has. */
export function defaultQuantization(quantizations: string[]): string | undefined {
  return quantizations.includes("Q4_K_M") ? "Q4_K_M" : quantizations[0];
}
