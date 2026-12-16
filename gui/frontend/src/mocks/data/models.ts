// What figures 5–8, 11 of the interim report show, as the core would return it.
// Screens are compared with the figures on this data: change it together with them.
import type { LocalModel, Model, SearchHit } from "../../api/types";

const GiB = 1024 ** 3;

function model(
  id: string,
  display_name: string,
  context_length: number,
  prices: [number, number] | null,
): Model {
  const [provider = "", ...rest] = id.split("/");
  return {
    id,
    provider,
    name: rest.join("/"),
    display_name,
    context_length,
    max_output: 8192,
    input_price: prices?.[0] ?? null,
    output_price: prices?.[1] ?? null,
    cache_read_price: null,
    tool_call: true,
    reasoning: false,
    attachment: provider !== "ollama",
    deprecated: false,
    favorite: false,
  };
}

export const models: Model[] = [
  model("anthropic/claude-sonnet-4-5", "claude-sonnet", 200_000, [3, 15]),
  model("openai/gpt-4o-mini", "gpt-4o-mini", 128_000, [0.15, 0.6]),
  model("ollama/qwen2.5-coder:7b", "qwen2.5-coder:7b", 32_768, null),
  model(
    "ollama/hf.co/Qwen/Qwen2.5-Coder-3B-Instruct-GGUF:Q4_K_M",
    "Qwen2.5-Coder-3B-Instruct",
    32_768,
    null,
  ),
];

export const localModels: LocalModel[] = [
  {
    id: 7,
    hf_repo: "Qwen/Qwen2.5-Coder-14B-Instruct-GGUF",
    quantization: "Q4_K_M",
    model: "ollama/hf.co/Qwen/Qwen2.5-Coder-14B-Instruct-GGUF:Q4_K_M",
    status: "downloading",
    progress: 2.1 / 9.0,
    size_bytes: 9.0 * GiB,
    error: null,
  },
  {
    id: 5,
    hf_repo: "Qwen/Qwen2.5-Coder-3B-Instruct-GGUF",
    quantization: "Q4_K_M",
    model: "ollama/hf.co/Qwen/Qwen2.5-Coder-3B-Instruct-GGUF:Q4_K_M",
    status: "ready",
    progress: 1,
    size_bytes: 1.9 * GiB,
    error: null,
  },
];

export const searchHits: SearchHit[] = [
  ["Qwen/Qwen2.5-Coder-7B-Instruct-GGUF", 4.7, 410_000],
  ["Qwen/Qwen2.5-Coder-14B-Instruct-GGUF", 9.0, 220_000],
  ["Qwen/Qwen2.5-Coder-32B-Instruct-GGUF", 19.9, 180_000],
  ["Qwen/Qwen2.5-Coder-3B-Instruct-GGUF", 1.9, 150_000],
  ["Qwen/Qwen3-Coder-30B-A3B-Instruct-GGUF", 18.6, 120_000],
].map(([hf_repo, gb, downloads]) => ({
  hf_repo: hf_repo as string,
  quantizations: ["Q4_K_M", "Q5_K_M", "Q8_0"],
  size_bytes: Math.round((gb as number) * GiB),
  downloads: downloads as number,
}));
