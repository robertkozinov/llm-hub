// Code blocks of answers, highlighted by shiki into React spans (never HTML strings). The
// colours are CSS variables mapped to the theme tokens in Chat.module.css.
import { keepPreviousData, useQuery, useQueryClient } from "@tanstack/react-query";
import type { HighlighterGeneric, ThemedToken } from "shiki";
import styles from "./Chat.module.css";

type Highlighter = HighlighterGeneric<string, string>;

const THEME = "llmhub";

async function createHighlighter(): Promise<Highlighter> {
  const { createHighlighter, createCssVariablesTheme, createJavaScriptRegexEngine } =
    await import("shiki");
  const theme = createCssVariablesTheme({ name: THEME, variablePrefix: "--shiki-" });
  // Names being declared (service Orders, type Foo) are coloured like functions (figure 6).
  theme.tokenColors = [
    ...(theme.tokenColors ?? []),
    {
      scope: ["entity.name.type", "entity.name.class.message"],
      settings: { foreground: "var(--shiki-token-function)" },
    },
  ];
  return (await createHighlighter({
    themes: [theme],
    langs: [],
    // The JS engine needs no WebAssembly: the same in WebKit, the browser and tests.
    engine: createJavaScriptRegexEngine(),
  })) as Highlighter;
}

function useTokens(code: string, lang: string, enabled: boolean): ThemedToken[][] | undefined {
  const queryClient = useQueryClient();
  const { data } = useQuery({
    queryKey: ["chat", "highlight", lang, code],
    queryFn: async () => {
      // One highlighter per app, kept in the app's query cache rather than a module variable.
      const highlighter = await queryClient.fetchQuery({
        queryKey: ["chat", "highlighter"],
        queryFn: createHighlighter,
        staleTime: Infinity,
        gcTime: Infinity,
      });
      const { bundledLanguages } = await import("shiki");
      if (!(lang in bundledLanguages)) return null;
      await highlighter.loadLanguage(lang as keyof typeof bundledLanguages);
      return highlighter.codeToTokens(code, { lang, theme: THEME }).tokens;
    },
    enabled: enabled && lang !== "",
    staleTime: Infinity,
    // Keyed by the code itself: old texts are dropped soon, the last colours stay until new ones.
    gcTime: 60_000,
    placeholderData: keepPreviousData,
    retry: false,
  });
  return data ?? undefined;
}

type Props = { code: string; lang: string; highlight: boolean };

export function CodeBlock({ code, lang, highlight }: Props) {
  const highlighted = useTokens(code, lang, highlight);
  // The previous colours are kept while new ones load; they fit only the same text.
  const tokens =
    highlighted &&
    highlighted.map((line) => line.map((t) => t.content).join("")).join("\n") === code
      ? highlighted
      : undefined;
  return (
    <pre className={styles.code}>
      <code>
        {tokens
          ? tokens.map((line, i) => (
              <span key={i} className={styles.codeLine}>
                {line.map((t, j) => (
                  <span key={j} style={{ color: t.color }}>
                    {t.content}
                  </span>
                ))}
                {"\n"}
              </span>
            ))
          : code}
      </code>
    </pre>
  );
}
