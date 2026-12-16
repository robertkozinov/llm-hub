import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useState, type MouseEvent } from "react";
import { api, apiList } from "../../api/client";
import { mcpServersKey } from "../../api/queries";
import type { McpServer, McpTool, ToolPermission } from "../../api/types";
import { Button } from "../../ui/Button";
import { ContextMenu } from "../../ui/ContextMenu";
import { Icon } from "../../ui/Icon";
import { List } from "../../ui/List";
import { Row } from "../../ui/Row";
import { Segmented } from "../../ui/Segmented";
import { Sheet } from "../../ui/Sheet";
import { Toggle } from "../../ui/Toggle";
import { ErrorLine } from "../../ui/ErrorLine";
import { iconFor, toolsCount } from "./names";
import styles from "./Mcp.module.css";
import { Parts } from "../../ui/Parts";

const path = (name: string) => `/api/mcp/servers/${encodeURIComponent(name)}`;

type Props = {
  servers: McpServer[] | undefined;
  error: unknown;
  /** The server whose reconnect is under way. */
  syncing: string | undefined;
  onSync: (name: string) => void;
  onChanged: (server: McpServer) => void;
  onEdit: (server: McpServer) => void;
};

export function ConnectedServers({ servers, error, syncing, onSync, onChanged, onEdit }: Props) {
  const queryClient = useQueryClient();
  const [expanded, setExpanded] = useState<string | null>(null);
  const [menu, setMenu] = useState<{ x: number; y: number; server: McpServer } | null>(null);
  const [deleting, setDeleting] = useState<McpServer | null>(null);
  const closeMenu = useCallback(() => setMenu(null), []);

  const toggle = useMutation({
    mutationFn: ({ name, enabled }: { name: string; enabled: boolean }) =>
      api<McpServer>(path(name), { method: "PATCH", json: { enabled } }),
    onSuccess: onChanged,
  });
  const remove = useMutation({
    mutationFn: (name: string) => api<unknown>(path(name), { method: "DELETE" }),
    onSuccess: (_, name) => {
      queryClient.setQueryData<McpServer[]>(mcpServersKey, (old = []) =>
        old.filter((s) => s.name !== name),
      );
      setExpanded((current) => (current === name ? null : current));
    },
    onSettled: () => queryClient.invalidateQueries({ queryKey: mcpServersKey }),
  });

  if (!servers) return <ErrorLine error={error} />;
  const closeDelete = () => setDeleting(null);
  if (servers.length === 0) {
    return (
      <p className={styles.note}>
        Серверов пока нет. Установите их из каталога или добавьте кнопкой «+».
      </p>
    );
  }

  // Row takes no attributes of its own, so its icon carries the server's name.
  const onContextMenu = (e: MouseEvent<HTMLDivElement>) => {
    const li = (e.target as HTMLElement).closest("li");
    const name = li?.querySelector<HTMLElement>("[data-name]")?.dataset.name;
    const server = servers.find((s) => s.name === name);
    if (!server) return;
    e.preventDefault();
    setMenu({ x: e.clientX, y: e.clientY, server });
  };

  const open = servers.find((s) => s.name === expanded);

  return (
    <>
      <ErrorLine error={error ?? toggle.error ?? remove.error} />
      <div className={styles.group} onContextMenu={onContextMenu}>
        <List>
          {servers.map((s) => (
            <ServerRow
              key={s.name}
              server={s}
              syncing={syncing === s.name}
              onSync={() => onSync(s.name)}
              onToggle={(enabled) => toggle.mutate({ name: s.name, enabled })}
              onOpen={() => setExpanded((current) => (current === s.name ? null : s.name))}
            />
          ))}
        </List>
      </div>
      {open && (
        <div className={styles.group}>
          <Tools server={open.name} />
        </div>
      )}
      {menu && (
        <ContextMenu
          x={menu.x}
          y={menu.y}
          onClose={closeMenu}
          items={[
            { label: "Изменить", onSelect: () => onEdit(menu.server) },
            { label: "Удалить", onSelect: () => setDeleting(menu.server) },
          ]}
        />
      )}
      {deleting && (
        <Sheet
          open
          title={`Удалить ${deleting.name}?`}
          description="Сервер будет удалён, его переменные окружения — стёрты из Keychain. Отменить это нельзя."
          onClose={closeDelete}
          actions={
            <>
              <Button onClick={closeDelete}>Отмена</Button>
              <Button
                variant="primary"
                onClick={() => {
                  remove.mutate(deleting.name);
                  setDeleting(null);
                }}
              >
                Удалить
              </Button>
            </>
          }
        >
          {null}
        </Sheet>
      )}
    </>
  );
}

type RowProps = {
  server: McpServer;
  syncing: boolean;
  onSync: () => void;
  onToggle: (enabled: boolean) => void;
  onOpen: () => void;
};

function ServerRow({ server: s, syncing, onSync, onToggle, onOpen }: RowProps) {
  const failed = s.enabled && s.status === "error";
  const subtitle = !s.enabled ? (
    <Parts
      items={[
        [s.transport, "link"],
        ["выключен", "muted"],
      ]}
    />
  ) : failed ? (
    `Не удалось подключиться: ${s.last_error ?? ""}`
  ) : s.status === "running" ? (
    <Parts
      items={[
        [s.transport, "link"],
        [toolsCount(s.tools), "muted"],
      ]}
    />
  ) : (
    <Parts
      items={[
        [s.transport, "link"],
        ["подключение…", "warning"],
      ]}
    />
  );
  const tone = failed ? styles.failed : s.enabled ? undefined : styles.off;
  return (
    <Row
      mono
      chevron
      onClick={onOpen}
      leading={
        <span className={tone} data-name={s.name}>
          <Icon name={failed ? "warning" : iconFor(s.name)} size={17} />
        </span>
      }
      title={s.name}
      subtitle={<span className={failed ? styles.failed : undefined}>{subtitle}</span>}
      trailing={
        // The row opens the tools on click; its controls must not.
        <span className={styles.controls} onClick={(e) => e.stopPropagation()}>
          {failed ? (
            <Button className={styles.action} onClick={onSync} disabled={syncing}>
              Повторить
            </Button>
          ) : (
            <Toggle label={s.name} checked={s.enabled} onChange={onToggle} />
          )}
        </span>
      }
    />
  );
}

const permissions: { value: ToolPermission; label: string }[] = [
  { value: "ask", label: "Спрашивать" },
  { value: "allow", label: "Разрешать" },
  { value: "deny", label: "Запрещать" },
];

function Tools({ server }: { server: string }) {
  const queryClient = useQueryClient();
  const key = ["mcp", "tools", server];
  const [selected, setSelected] = useState<string | null>(null);
  const tools = useQuery({
    queryKey: key,
    queryFn: () => apiList<McpTool>(`${path(server)}/tools`),
  });
  const setPermission = useMutation({
    mutationFn: ({ tool, permission }: { tool: string; permission: ToolPermission }) =>
      api<McpTool>(`${path(server)}/tools/${encodeURIComponent(tool)}`, {
        method: "PATCH",
        json: { permission },
      }),
    onSuccess: (tool) =>
      queryClient.setQueryData<McpTool[]>(key, (old = []) =>
        old.map((t) => (t.name === tool.name ? tool : t)),
      ),
  });

  const tool = tools.data?.find((t) => t.name === selected);
  return (
    <List title={`Инструменты ${server}`}>
      <li className={styles.tools}>
        <ErrorLine error={tools.error ?? setPermission.error} />
        {tools.data?.length === 0 && <span className={styles.note}>Инструментов нет</span>}
        <div className={styles.chips}>
          {tools.data?.map((t) => (
            <button
              key={t.name}
              type="button"
              className={styles.chip}
              aria-pressed={t.name === selected}
              onClick={() => setSelected((s) => (s === t.name ? null : t.name))}
            >
              {t.name}
            </button>
          ))}
        </div>
        {tool && (
          <div className={styles.toolDetail}>
            <span className={styles.toolDescription}>{tool.description || tool.name}</span>
            {/* One change at a time: a second click would race the first PATCH. */}
            <fieldset className={styles.permission} disabled={setPermission.isPending}>
              <Segmented<ToolPermission>
                label={`Разрешение ${tool.name}`}
                value={tool.permission}
                onChange={(permission) => setPermission.mutate({ tool: tool.name, permission })}
                options={permissions}
              />
            </fieldset>
          </div>
        )}
      </li>
    </List>
  );
}
