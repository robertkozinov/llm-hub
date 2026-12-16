// Files of «@»: read in the page and sent inside the message, so only what a model can take —
// text, and the pictures OpenAI-style providers accept — and not more than a message can carry.
import type { ContentPart } from "../../api/types";
import { fileText, type Attachment } from "./turn";

export type PreparedFile = Attachment & { part: ContentPart; bytes: number };

/** The core takes up to 32 MB a message; base64 of pictures grows by a third. */
export const MAX_BYTES = 20 * 1024 * 1024;

const IMAGES = new Set(["image/png", "image/jpeg", "image/gif", "image/webp"]);

const TEXT_TYPES = /^(text\/|application\/(json|xml|x-yaml|yaml|toml|javascript|x-sh|sql)$)/;

const TEXT_EXTENSIONS = new Set(
  (
    "txt md markdown rst json jsonl yaml yml toml ini cfg conf env csv tsv log xml html css scss " +
    "js jsx mjs cjs ts tsx go py rb rs java kt kts swift c h cc cpp hpp cs php sh bash zsh fish " +
    "sql proto graphql gql lua pl r scala dart vue svelte tf hcl dockerfile makefile gitignore mod sum"
  ).split(" "),
);

/** Looked at before sending: a NUL byte in the first KB means the file is binary. */
const SNIFF_BYTES = 4096;

export class AttachError extends Error {}

function refused(name: string) {
  return new AttachError(
    `Файл «${name}» нельзя прикрепить: подходят текстовые файлы и картинки PNG, JPEG, GIF, WebP.`,
  );
}

function extension(name: string): string {
  const base = name.toLowerCase();
  const dot = base.lastIndexOf(".");
  return dot === -1 ? base : base.slice(dot + 1);
}

function dataUrl(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result));
    reader.onerror = () => reject(reader.error);
    reader.readAsDataURL(file);
  });
}

async function prepare(file: File): Promise<PreparedFile> {
  if (IMAGES.has(file.type)) {
    return {
      name: file.name,
      kind: "image",
      bytes: file.size,
      part: { type: "image_url", image_url: { url: await dataUrl(file) } },
    };
  }
  if (!TEXT_TYPES.test(file.type) && !TEXT_EXTENSIONS.has(extension(file.name))) {
    throw refused(file.name);
  }
  const head = new Uint8Array(await file.slice(0, SNIFF_BYTES).arrayBuffer());
  if (head.includes(0)) throw refused(file.name);
  return {
    name: file.name,
    kind: "text",
    bytes: file.size,
    part: { type: "text", text: fileText(file.name, await file.text()) },
  };
}

/** Checks the size of all files of the message before reading any of them. */
export async function prepareFiles(files: File[], attached: number): Promise<PreparedFile[]> {
  const total = files.reduce((sum, f) => sum + f.size, attached);
  if (total > MAX_BYTES) {
    throw new AttachError("Файлы больше 20 МБ: столько не отправить одним сообщением.");
  }
  return Promise.all(files.map(prepare));
}
