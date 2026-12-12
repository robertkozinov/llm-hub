// Answers are the model's text: markdown without raw HTML (no rehype-raw), and links leave for
// the system browser instead of navigating the app's window.
import { memo, type ReactNode } from "react";
import ReactMarkdown, { type Components } from "react-markdown";
import remarkGfm from "remark-gfm";
import { CodeBlock } from "./CodeBlock";
import { openExternal } from "./openExternal";

const WEB_URL = /^https?:\/\//i;

function ExternalLink({ href, children }: { href?: string; children?: ReactNode }) {
  // Anything but a web address (javascript:, file:, a relative path) is shown as plain text.
  const url = href && WEB_URL.test(href) ? href : undefined;
  return (
    <a
      href={url}
      title={url}
      onClick={(e) => {
        e.preventDefault();
        if (url) void openExternal(url);
      }}
      // A middle click would open the address inside the app's own WebView.
      onAuxClick={(e) => e.preventDefault()}
    >
      {children}
    </a>
  );
}

function components(settled: boolean): Components {
  return {
    a: ({ href, children }) => <ExternalLink href={href}>{children}</ExternalLink>,
    // A remote picture would be fetched by the window itself: shown as a link instead.
    img: ({ src, alt }) => (
      <ExternalLink href={typeof src === "string" ? src : undefined}>{alt || src}</ExternalLink>
    ),
    pre: ({ children }) => <>{children}</>,
    code: ({ className, children }) => {
      const text = String(children ?? "");
      const lang = /language-([\w+-]+)/.exec(className ?? "")?.[1];
      // Fenced blocks have a language or span lines; the rest is inline code.
      if (lang === undefined && !text.includes("\n")) return <code>{children}</code>;
      return <CodeBlock code={text.replace(/\n$/, "")} lang={lang ?? ""} highlight={settled} />;
    },
  };
}

const streaming = components(false);
const settledComponents = components(true);

/** Re-rendered only when its own text changes: the feed redraws on every delta of a turn. */
export const Markdown = memo(function Markdown({
  text,
  settled,
}: {
  text: string;
  /** A streaming answer is not highlighted: its last block is still growing. */
  settled: boolean;
}) {
  return (
    <ReactMarkdown
      remarkPlugins={[remarkGfm]}
      components={settled ? settledComponents : streaming}
      skipHtml
    >
      {text}
    </ReactMarkdown>
  );
});
