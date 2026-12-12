import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useState } from "react";
import { api, apiList, isUnavailable } from "../../api/client";
import type { CatalogEntry, McpServer } from "../../api/types";
import { ScreenToolbar } from "../../app/Toolbar";
import { Button } from "../../ui/Button";
import { Icon } from "../../ui/Icon";
import { List } from "../../ui/List";
import { Row } from "../../ui/Row";
import { SearchField } from "../../ui/SearchField";
import { Segmented } from "../../ui/Segmented";
import { ErrorLine } from "../../ui/ErrorLine";
import { IntegrationsBanner } from "../../ui/IntegrationsBanner";
import { useDebounced } from "../../ui/useDebounced";
import { ConnectedServers, serversKey } from "./ConnectedServers";
import { iconFor, packageLabel, shortName } from "./names";
import { ServerSheet, type SheetMode } from "./ServerSheet";
import styles from "./Mcp.module.css";
import { Parts } from "../../ui/Parts";

type View = "catalog" | "connected";

/** A server is still connecting while it is on but neither running nor failed. */
function connecting(s: McpServer): boolean {
  return s.enabled && s.status === "stopped";
}

export default function McpScreen() {
  const [view, setView] = useState<View>("catalog");
  const [query, setQuery] = useState("");
  const debounced = useDebounced(query.trim(), 300);
  const [sheet, setSheet] = useState<SheetMode | null>(null);
  // Only servers changed from this screen are polled for: after a restart of serve every server
  // is "stopped" until used, and that is not worth a request a second.
  const [watched, setWatched] = useState<ReadonlySet<string>>(new Set());
  const queryClient = useQueryClient();

  const servers = useQuery({
    queryKey: serversKey,
    queryFn: async () => {
      const data = await apiList<McpServer>("/api/mcp/servers");
      // A server that came up or failed is no longer waited for, even if it stops later.
      setWatched((names) => {
        const still = [...names].filter((name) => {
          const s = data.find((x) => x.name === name);
          return s !== undefined && connecting(s);
        });
        return still.length === names.size ? names : new Set(still);
      });
      return data;
    },
    refetchInterval: (q) =>
      q.state.data?.some((s) => watched.has(s.name) && connecting(s)) ? 1000 : false,
  });
  const catalog = useQuery({
    queryKey: ["mcp", "catalog", debounced],
    queryFn: () =>
      apiList<CatalogEntry>(
        `/api/mcp/catalog${debounced ? `?${new URLSearchParams({ query: debounced })}` : ""}`,
      ),
    enabled: view === "catalog",
    placeholderData: keepPreviousData,
  });

  const putServer = useCallback(
    (server: McpServer) => {
      queryClient.setQueryData<McpServer[]>(serversKey, (old = []) =>
        old.some((s) => s.name === server.name)
          ? old.map((s) => (s.name === server.name ? server : s))
          : [...old, server].sort((a, b) => a.name.localeCompare(b.name)),
      );
      if (connecting(server)) setWatched((names) => new Set(names).add(server.name));
    },
    [queryClient],
  );

  const sync = useMutation({
    mutationFn: (name: string) =>
      api<McpServer>(`/api/mcp/servers/${encodeURIComponent(name)}/sync`, {
        method: "POST",
        json: {},
      }),
    onSuccess: (server) => {
      putServer(server);
      void queryClient.invalidateQueries({ queryKey: ["mcp", "tools", server.name] });
    },
    // A failed connect leaves the reason in the server's last_error.
    onError: () => queryClient.invalidateQueries({ queryKey: serversKey }),
  });

  const refresh = useMutation({
    mutationFn: () => api<unknown>("/api/mcp/catalog/refresh", { method: "POST", json: {} }),
    // The service sends the new catalog to the core in the background; ask again a bit later.
    onSuccess: () =>
      setTimeout(() => void queryClient.invalidateQueries({ queryKey: ["mcp", "catalog"] }), 3000),
  });

  const closeSheet = useCallback(() => setSheet(null), []);
  const sheetDone = useCallback(
    (server: McpServer) => {
      putServer(server);
      setSheet(null);
      setView("connected");
    },
    [putServer],
  );

  const toolbar = (
    <ScreenToolbar
      title="MCP-серверы"
      actions={
        <>
          <span className={styles.toolbarSegmented}>
            <Segmented<View>
              label="Вид"
              value={view}
              onChange={setView}
              options={[
                { value: "catalog", label: "Каталог" },
                { value: "connected", label: "Подключённые" },
              ]}
            />
          </span>
          {view === "catalog" ? (
            <SearchField
              label="Поиск в каталоге"
              placeholder="Поиск в каталоге"
              value={query}
              onChange={setQuery}
            />
          ) : (
            <Button
              variant="icon"
              icon="plus"
              aria-label="Добавить сервер"
              onClick={() => setSheet({ kind: "manual" })}
            />
          )}
        </>
      }
    />
  );

  if (isUnavailable(catalog.error, servers.error)) {
    return (
      <>
        {toolbar}
        <IntegrationsBanner
          onRetry={() => {
            if (catalog.error) void catalog.refetch();
            if (servers.error) void servers.refetch();
          }}
        />
      </>
    );
  }

  return (
    <>
      {toolbar}
      <div className={styles.content}>
        {view === "catalog" ? (
          <Catalog
            entries={catalog.data}
            error={catalog.error ?? refresh.error}
            refreshing={refresh.isPending}
            onRefresh={() => refresh.mutate()}
            servers={servers.data ?? []}
            onInstall={(entry) => setSheet({ kind: "catalog", entry })}
          />
        ) : (
          <ConnectedServers
            servers={servers.data}
            error={servers.error ?? sync.error}
            syncing={sync.isPending ? sync.variables : undefined}
            onSync={(name) => sync.mutate(name)}
            onChanged={putServer}
            onEdit={(server) => setSheet({ kind: "edit", server })}
          />
        )}
      </div>
      {sheet && <ServerSheet mode={sheet} onClose={closeSheet} onDone={sheetDone} />}
    </>
  );
}

type CatalogProps = {
  entries: CatalogEntry[] | undefined;
  error: unknown;
  refreshing: boolean;
  onRefresh: () => void;
  servers: McpServer[];
  onInstall: (entry: CatalogEntry) => void;
};

function Catalog({ entries, error, refreshing, onRefresh, servers, onInstall }: CatalogProps) {
  const refreshButton = (
    <button type="button" className={styles.linkButton} disabled={refreshing} onClick={onRefresh}>
      Обновить каталог
    </button>
  );
  if (!entries) return <ErrorLine error={error} />;
  if (entries.length === 0) {
    return (
      <>
        <ErrorLine error={error} />
        <p className={styles.note}>Ничего не найдено. {refreshButton}</p>
      </>
    );
  }

  const recommended = entries.filter((e) => e.is_recommended);
  const rest = entries.filter((e) => !e.is_recommended);
  const footer = <>Источник: MCP Registry. {refreshButton}</>;
  const row = (entry: CatalogEntry) => {
    const name = shortName(entry.registry_name);
    const connected = servers.some((s) => s.catalog_entry === entry.registry_name);
    return (
      <Row
        key={entry.registry_name}
        mono
        leading={<Icon name={iconFor(name)} size={17} />}
        title={name}
        subtitle={
          <Parts
            items={[
              [entry.description, "muted"],
              [packageLabel(entry.package_type), "link"],
            ]}
          />
        }
        trailing={
          connected ? (
            <Button variant="quiet" disabled className={`${styles.action} ${styles.stateButton}`}>
              Подключён
            </Button>
          ) : (
            <Button className={styles.action} onClick={() => onInstall(entry)}>
              {entry.package_type === "remote" ? "Подключить" : "Установить"}
            </Button>
          )
        }
      />
    );
  };

  return (
    <>
      <ErrorLine error={error} />
      {recommended.length > 0 && (
        <div className={styles.group}>
          <List title="Рекомендованные" footer={rest.length ? undefined : footer}>
            {recommended.map(row)}
          </List>
        </div>
      )}
      {rest.length > 0 && (
        <div className={styles.group}>
          <List title="Все серверы" footer={footer}>
            {rest.map(row)}
          </List>
        </div>
      )}
    </>
  );
}
