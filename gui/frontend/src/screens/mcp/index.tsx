import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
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
import { mcpServersKey, useMcpServers } from "../../api/queries";
import { ConnectedServers } from "./ConnectedServers";
import { iconFor, packageLabel, shortName } from "./names";
import { ServerSheet, type SheetMode } from "./ServerSheet";
import styles from "./Mcp.module.css";
import { Parts } from "../../ui/Parts";

type View = "catalog" | "connected";

const CATALOG_REFRESH_MS = 3000;
/** The service fills an empty catalog in the background, minutes on its first start. */
const EMPTY_CATALOG_POLL_MS = 5_000;
/** The core has no pages: a search answers with every match, the screen shows this many. */
const SEARCH_LIMIT = 100;
/** Still without pages in the core, a shorter search is most of the catalog. */
const SEARCH_MIN_CHARS = 3;
/** A search's answer can be megabytes: do not keep old ones for the default five minutes. */
const SEARCH_GC_MS = 30_000;
/** Nearly every registry name starts with one of these, a search for them is the whole catalog. */
const COMMON_PREFIX = /^io\.(github\.)?/i;

/** What to ask the core for the typed text; "" while it is too short to search. */
function searchTerm(typed: string): string {
  const term = typed.replace(COMMON_PREFIX, "");
  return term.length >= SEARCH_MIN_CHARS ? term : "";
}

/** A server is still connecting while it is on but neither running nor failed. */
function connecting(s: McpServer): boolean {
  return s.enabled && s.status === "stopped";
}

export default function McpScreen() {
  const [view, setView] = useState<View>("catalog");
  const [query, setQuery] = useState("");
  const debounced = useDebounced(query.trim(), 300);
  // The whole catalog is ~27 thousand entries: without a search only the recommended are asked.
  const search = searchTerm(debounced);
  const [sheet, setSheet] = useState<SheetMode | null>(null);
  // Only servers changed from this screen are polled for: after a restart of serve every server
  // is "stopped" until used, and that is not worth a request a second. A ref, not state: the
  // poll interval is read by the query on each answer, nothing on screen depends on it.
  const watched = useRef(new Set<string>());
  const queryClient = useQueryClient();

  const servers = useMcpServers({
    refetchInterval: (data = []) => {
      // A server that came up or failed is no longer waited for, even if it stops later.
      for (const name of watched.current) {
        const s = data.find((x) => x.name === name);
        if (!s || !connecting(s)) watched.current.delete(name);
      }
      return watched.current.size > 0 ? 1000 : false;
    },
  });
  const catalog = useQuery({
    queryKey: ["mcp", "catalog", search],
    queryFn: () =>
      apiList<CatalogEntry>(
        `/api/mcp/catalog?${new URLSearchParams(search ? { query: search } : { recommended: "true" })}`,
      ),
    enabled: view === "catalog",
    placeholderData: keepPreviousData,
    ...(search ? { gcTime: SEARCH_GC_MS } : {}),
    refetchInterval: (q) => (!search && q.state.data?.length === 0 ? EMPTY_CATALOG_POLL_MS : false),
  });

  const putServer = useCallback(
    (server: McpServer) => {
      // Watched first: the cache update below makes the query read the poll interval.
      if (connecting(server)) watched.current.add(server.name);
      queryClient.setQueryData<McpServer[]>(mcpServersKey, (old = []) =>
        old.some((s) => s.name === server.name)
          ? old.map((s) => (s.name === server.name ? server : s))
          : [...old, server].sort((a, b) => a.name.localeCompare(b.name)),
      );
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
    onError: () => queryClient.invalidateQueries({ queryKey: mcpServersKey }),
  });

  // The service sends the new catalog to the core in the background; ask again a bit later.
  const [refreshed, setRefreshed] = useState(0);
  useEffect(() => {
    if (refreshed === 0) return;
    const timer = setTimeout(
      () => void queryClient.invalidateQueries({ queryKey: ["mcp", "catalog"] }),
      CATALOG_REFRESH_MS,
    );
    return () => clearTimeout(timer);
  }, [refreshed, queryClient]);
  const refresh = useMutation({
    mutationFn: () => api<unknown>("/api/mcp/catalog/refresh", { method: "POST", json: {} }),
    onSuccess: () => setRefreshed((n) => n + 1),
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
            searching={search !== ""}
            tooShort={debounced !== "" && search === ""}
            stale={catalog.isPlaceholderData}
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
  /** Entries of a search, not the recommended ones. */
  searching: boolean;
  /** Something is typed, not enough to search. */
  tooShort: boolean;
  /** The entries answer the previous search, the current one is on its way. */
  stale: boolean;
  error: unknown;
  refreshing: boolean;
  onRefresh: () => void;
  servers: McpServer[];
  onInstall: (entry: CatalogEntry) => void;
};

function Catalog({
  entries,
  searching,
  tooShort,
  stale,
  error,
  refreshing,
  onRefresh,
  servers,
  onInstall,
}: CatalogProps) {
  const refreshButton = (
    <button type="button" className={styles.linkButton} disabled={refreshing} onClick={onRefresh}>
      Обновить каталог
    </button>
  );
  // An empty old answer says nothing about the search on its way: neither "nothing found" nor
  // "loading" would be true.
  if (!entries || (stale && entries.length === 0)) return <ErrorLine error={error} />;
  if (entries.length === 0) {
    return (
      <>
        <ErrorLine error={error} />
        <p className={styles.note}>
          {searching
            ? "Ничего не найдено."
            : "Каталог MCP загружается. При первом запуске это занимает несколько минут."}{" "}
          {refreshButton}
        </p>
      </>
    );
  }

  const shown = searching ? entries.slice(0, SEARCH_LIMIT) : entries;
  const recommended = shown.filter((e) => e.is_recommended);
  const rest = searching ? shown.filter((e) => !e.is_recommended) : [];
  const footer = (
    <>
      {searching
        ? entries.length > SEARCH_LIMIT &&
          `Показаны первые ${SEARCH_LIMIT} из ${entries.length}, уточните запрос. `
        : tooShort
          ? "Введите ещё символ. "
          : "Остальные серверы — через поиск по названию. "}
      Источник: MCP Registry. {refreshButton}
    </>
  );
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
