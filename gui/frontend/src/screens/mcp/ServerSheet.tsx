import { useMutation } from "@tanstack/react-query";
import { useCallback, useId, useState, type FormEvent } from "react";
import { api, ApiError } from "../../api/client";
import type { CatalogEntry, McpServer, McpTransport, NewMcpServer } from "../../api/types";
import { errorText } from "../../i18n";
import { Button } from "../../ui/Button";
import { Segmented } from "../../ui/Segmented";
import { Sheet } from "../../ui/Sheet";
import { SERVER_NAME, shortName, suggestedName } from "./names";
import styles from "./Mcp.module.css";

export type SheetMode =
  | { kind: "catalog"; entry: CatalogEntry }
  | { kind: "manual" }
  | { kind: "edit"; server: McpServer };

type Props = {
  mode: SheetMode;
  onClose: () => void;
  /** The server as the core answered: created, or changed in edit mode. */
  onDone: (server: McpServer) => void;
};

type EnvPair = { key: string; value: string };

/**
 * Installs a server from the catalog, adds one by hand or replaces its env. The core does not
 * give out the env names a catalog entry wants, so the user types the pairs (the entry's
 * description is the hint).
 */
export function ServerSheet({ mode, onClose, onDone }: Props) {
  const formId = useId();
  const [name, setName] = useState(mode.kind === "catalog" ? suggestedName(mode.entry) : "");
  const [transport, setTransport] = useState<McpTransport>("stdio");
  const [command, setCommand] = useState("");
  const [env, setEnv] = useState<EnvPair[]>([]);

  const save = useMutation({
    mutationFn: () => {
      const pairs = env.filter((p) => p.key.trim() !== "");
      const envObject = Object.fromEntries(pairs.map((p) => [p.key.trim(), p.value]));
      if (mode.kind === "edit") {
        return api<McpServer>(`/api/mcp/servers/${encodeURIComponent(mode.server.name)}`, {
          method: "PATCH",
          json: { env: envObject },
        });
      }
      const body: NewMcpServer =
        mode.kind === "catalog"
          ? { name, catalog_entry: mode.entry.registry_name }
          : { name, transport, command_or_url: command.trim() };
      if (pairs.length > 0) body.env = envObject;
      return api<McpServer>("/api/mcp/servers", { method: "POST", json: body });
    },
    onSuccess: onDone,
  });

  const nameInvalid = mode.kind !== "edit" && name !== "" && !SERVER_NAME.test(name);
  const hasPair = env.some((p) => p.key.trim() !== "");
  // An empty set would wipe the server's tokens; clearing them is not what «Изменить» is for.
  const ready =
    mode.kind === "edit"
      ? hasPair
      : SERVER_NAME.test(name) && (mode.kind === "catalog" || command.trim() !== "");
  const error = save.error;
  const nameError =
    error instanceof ApiError && (error.param === "name" || error.code === "mcp_server_name_taken");

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (ready && !save.isPending) save.mutate();
  };
  const close = useCallback(() => onClose(), [onClose]);

  const setPair = (i: number, pair: Partial<EnvPair>) =>
    setEnv((all) => all.map((p, j) => (j === i ? { ...p, ...pair } : p)));

  const { title, verb, description } = texts(mode);

  return (
    <Sheet
      open
      title={title}
      description={description}
      onClose={close}
      actions={
        <>
          <Button onClick={close}>Отмена</Button>
          <Button variant="primary" type="submit" form={formId} disabled={!ready || save.isPending}>
            {verb}
          </Button>
        </>
      }
    >
      <form id={formId} className={styles.form} onSubmit={submit} noValidate>
        {mode.kind !== "edit" && (
          <label className={styles.field}>
            <span className={styles.label}>Имя сервера</span>
            <input
              className={styles.input}
              value={name}
              onChange={(e) => setName(e.target.value)}
              spellCheck={false}
              aria-invalid={nameInvalid || nameError}
            />
            {nameInvalid && (
              <span className={styles.fieldError}>
                Латиница, цифры и «-», до 32 символов; первый символ — буква или цифра.
              </span>
            )}
            {!nameInvalid && nameError && (
              <span className={styles.fieldError}>{errorText(error)}</span>
            )}
          </label>
        )}
        {mode.kind === "manual" && (
          <>
            <div className={styles.field}>
              <span className={styles.label}>Транспорт</span>
              <Segmented<McpTransport>
                label="Транспорт"
                value={transport}
                onChange={setTransport}
                options={[
                  { value: "stdio", label: "stdio" },
                  { value: "http", label: "HTTP" },
                ]}
              />
            </div>
            <label className={styles.field}>
              <span className={styles.label}>{transport === "stdio" ? "Команда" : "URL"}</span>
              <input
                className={`${styles.input} mono`}
                value={command}
                onChange={(e) => setCommand(e.target.value)}
                spellCheck={false}
                placeholder={
                  transport === "stdio" ? "npx -y @modelcontextprotocol/server-…" : "https://…"
                }
              />
            </label>
          </>
        )}
        <div className={styles.field}>
          <span className={styles.label}>Переменные окружения</span>
          {env.map((pair, i) => (
            <div key={i} className={styles.envRow}>
              <input
                className={`${styles.input} mono`}
                aria-label={`Переменная ${i + 1}`}
                placeholder="ИМЯ"
                value={pair.key}
                onChange={(e) => setPair(i, { key: e.target.value })}
                spellCheck={false}
              />
              <input
                className={`${styles.input} mono`}
                aria-label={`Значение ${i + 1}`}
                placeholder="значение"
                type="password"
                autoComplete="off"
                value={pair.value}
                onChange={(e) => setPair(i, { value: e.target.value })}
              />
              <Button
                variant="icon"
                icon="x"
                aria-label={`Убрать переменную ${i + 1}`}
                onClick={() => setEnv((all) => all.filter((_, j) => j !== i))}
              />
            </div>
          ))}
          <div>
            <Button icon="plus" onClick={() => setEnv((all) => [...all, { key: "", value: "" }])}>
              Добавить переменную
            </Button>
          </div>
          <span className={styles.hint}>
            {mode.kind === "edit"
              ? "Новый набор заменит прежний. Значения хранятся в связке ключей и не показываются."
              : "Значения хранятся в связке ключей и не показываются."}
          </span>
        </div>
        {error && !nameError && (
          <p className={styles.fieldError} role="alert">
            {errorText(error)}
          </p>
        )}
      </form>
    </Sheet>
  );
}

function texts(mode: SheetMode) {
  switch (mode.kind) {
    case "catalog": {
      const verb = mode.entry.package_type === "remote" ? "Подключить" : "Установить";
      return {
        verb,
        title: `${verb} ${shortName(mode.entry.registry_name)}`,
        description: mode.entry.description || mode.entry.registry_name,
      };
    }
    case "manual":
      return { verb: "Добавить", title: "Новый MCP-сервер", description: undefined };
    case "edit":
      return { verb: "Сохранить", title: `Изменить ${mode.server.name}`, description: undefined };
  }
}
