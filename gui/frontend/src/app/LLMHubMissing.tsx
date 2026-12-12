import styles from "./LLMHubMissing.module.css";

/** Instead of any screen when the app found no llmhub: everything goes through it. */
export function LLMHubMissing() {
  return (
    <div className={styles.missing}>
      <h2>Не найдена программа llmhub</h2>
      <p>LLM Hub работает через шлюз llmhub. Соберите его из папки проекта:</p>
      <code>cd core && go build -o ~/.local/bin/llmhub ./cmd/llmhub</code>
      <p>
        и перезапустите LLM Hub. Приложение ищет llmhub рядом с собой, в PATH, в ~/.local/bin,
        /opt/homebrew/bin и /usr/local/bin.
      </p>
    </div>
  );
}
