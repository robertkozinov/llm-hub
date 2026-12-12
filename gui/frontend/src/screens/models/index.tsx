import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { useAppInfo } from "../../api/app";
import { api, ApiError, apiList, isUnavailable } from "../../api/client";
import type { LocalModel, Model, NewLocalModel, SearchHit } from "../../api/types";
import { ScreenToolbar } from "../../app/Toolbar";
import { Button } from "../../ui/Button";
import { Icon } from "../../ui/Icon";
import { List } from "../../ui/List";
import { ProgressRing } from "../../ui/ProgressRing";
import { Row } from "../../ui/Row";
import { SearchField } from "../../ui/SearchField";
import { Segmented } from "../../ui/Segmented";
import { ErrorLine } from "../../ui/ErrorLine";
import { IntegrationsBanner } from "../../ui/IntegrationsBanner";
import { useDebounced } from "../../ui/useDebounced";
import {
  MODEL_MEMORY_SHARE,
  contextLabel,
  defaultQuantization,
  gb,
  gbNumber,
  modelName,
  wholeGb,
} from "./format";
import styles from "./Models.module.css";
import { Parts, type Part } from "../../ui/Parts";

type View = "catalog" | "installed";

const localModelsKey = ["local-models"] as const;
const ollamaKey = ["models", "ollama"] as const;

export default function ModelsScreen() {
  const [view, setView] = useState<View>("catalog");
  const [query, setQuery] = useState("");
  const debounced = useDebounced(query.trim(), 300);
  const queryClient = useQueryClient();
  const memory = useAppInfo().data?.memory_bytes;

  const local = useQuery({
    queryKey: localModelsKey,
    queryFn: async () => {
      const before = queryClient.getQueryData<LocalModel[]>(localModelsKey) ?? [];
      const now = await apiList<LocalModel>("/api/local-models");
      // A finished download adds the model's context to the core's catalog.
      const finished = now.some(
        (m) => m.status === "ready" && before.some((b) => b.id === m.id && b.status !== "ready"),
      );
      if (finished) void queryClient.invalidateQueries({ queryKey: ollamaKey });
      return now;
    },
    refetchInterval: (q) => (q.state.data?.some((m) => m.status === "downloading") ? 1000 : false),
  });
  const ollama = useQuery({
    queryKey: ollamaKey,
    queryFn: () => apiList<Model>("/api/models?provider=ollama"),
  });
  const search = useQuery({
    queryKey: ["local-models", "search", debounced],
    queryFn: () =>
      apiList<SearchHit>(`/api/local-models/search?${new URLSearchParams({ query: debounced })}`),
    enabled: view === "catalog",
    // The old results stay while the next query loads, so rows do not blink at every keystroke.
    placeholderData: keepPreviousData,
  });

  const download = useMutation({
    mutationFn: (body: NewLocalModel) =>
      api<LocalModel>("/api/local-models", { method: "POST", json: body }),
    onSuccess: (created) => {
      queryClient.setQueryData<LocalModel[]>(localModelsKey, (old = []) => [
        ...old.filter((m) => m.id !== created.id),
        created,
      ]);
    },
    onSettled: () => queryClient.invalidateQueries({ queryKey: localModelsKey }),
  });
  // Ids with a DELETE on the way: a second click on the ring must not send another.
  const [removing, setRemoving] = useState<ReadonlySet<number>>(new Set());
  const remove = useMutation({
    mutationFn: async (id: number) => {
      try {
        await api<unknown>(`/api/local-models/${id}`, { method: "DELETE" });
      } catch (e) {
        // Already gone is what the user wanted.
        if (!(e instanceof ApiError && e.code === "local_model_not_found")) throw e;
      }
    },
    onSuccess: (_, id) => {
      queryClient.setQueryData<LocalModel[]>(localModelsKey, (old = []) =>
        old.filter((m) => m.id !== id),
      );
    },
    onSettled: (_, __, id) => {
      setRemoving((ids) => new Set([...ids].filter((x) => x !== id)));
      return queryClient.invalidateQueries({ queryKey: localModelsKey });
    },
  });

  const contextOf = (m: LocalModel) =>
    ollama.data?.find((o) => o.id === m.model)?.context_length ?? null;
  const tooBig = (size: number | null) =>
    size !== null && memory !== undefined && size > memory * MODEL_MEMORY_SHARE;

  const toolbar = (
    <ScreenToolbar
      title="Модели"
      actions={
        <>
          <span className={styles.toolbarSegmented}>
            <Segmented<View>
              label="Вид"
              value={view}
              onChange={setView}
              options={[
                { value: "catalog", label: "Каталог" },
                { value: "installed", label: "Установленные" },
              ]}
            />
          </span>
          {view === "catalog" && (
            <SearchField
              label="Поиск моделей"
              placeholder="Поиск на Hugging Face"
              value={query}
              onChange={setQuery}
            />
          )}
        </>
      }
    />
  );

  if (isUnavailable(search.error, local.error)) {
    return (
      <>
        {toolbar}
        <IntegrationsBanner
          onRetry={() => {
            if (search.error) void search.refetch();
            if (local.error) void local.refetch();
          }}
        />
      </>
    );
  }

  const localModels = local.data ?? [];
  const footer =
    memory !== undefined
      ? `Доступно для моделей: ${wholeGb(memory * MODEL_MEMORY_SHARE)} ГБ объединённой памяти. Модели запускаются через Ollama.`
      : undefined;

  const stop = (m: LocalModel) => {
    if (removing.has(m.id)) return;
    setRemoving((ids) => new Set(ids).add(m.id));
    remove.mutate(m.id);
  };
  const modelRow = (key: string, name: string, info: RowInfo) => (
    <Row
      key={key}
      mono
      title={name}
      subtitle={<span className={info.error ? styles.error : undefined}>{info.subtitle}</span>}
      trailing={info.action}
    />
  );

  return (
    <>
      {toolbar}
      <div className={styles.content}>
        <ErrorLine error={download.error ?? remove.error} />
        {view === "catalog" ? (
          <>
            <p className={styles.caption}>
              Результаты поиска на Hugging Face, формат GGUF, сортировка по загрузкам
            </p>
            {search.data?.length === 0 && <p className={styles.empty}>Ничего не найдено</p>}
            <ErrorLine error={search.error} />
            {search.data && search.data.length > 0 && (
              <List footer={footer}>
                {search.data.map((hit) => {
                  const quantization = defaultQuantization(hit.quantizations);
                  const installed = localModels.find(
                    (m) => m.hf_repo === hit.hf_repo && m.quantization === (quantization ?? null),
                  );
                  const info = installed
                    ? localInfo(installed, contextOf(installed), stop, hit.size_bytes)
                    : {
                        subtitle: modelLine(quantization, hit.size_bytes),
                        action: tooBig(hit.size_bytes) ? (
                          <NotEnoughMemory />
                        ) : (
                          <Button
                            className={styles.action}
                            disabled={download.isPending}
                            onClick={() => download.mutate({ hf_repo: hit.hf_repo, quantization })}
                          >
                            Скачать
                          </Button>
                        ),
                      };
                  if (installed?.status === "error") {
                    info.action = (
                      <Button
                        className={styles.action}
                        disabled={download.isPending}
                        onClick={() => download.mutate({ hf_repo: hit.hf_repo, quantization })}
                      >
                        Скачать
                      </Button>
                    );
                  }
                  return modelRow(hit.hf_repo, modelName(hit.hf_repo), info);
                })}
              </List>
            )}
            {!search.data?.length && footer && <p className={styles.footer}>{footer}</p>}
          </>
        ) : (
          <>
            {local.data?.length === 0 && <p className={styles.empty}>Локальных моделей пока нет</p>}
            {localModels.length > 0 && (
              <List footer={footer}>
                {localModels.map((m) => {
                  const info = localInfo(m, contextOf(m), stop);
                  if (m.status !== "downloading") {
                    info.action = (
                      <Button className={styles.action} onClick={() => stop(m)}>
                        Удалить
                      </Button>
                    );
                  }
                  return modelRow(String(m.id), modelName(m.hf_repo), info);
                })}
              </List>
            )}
            {!localModels.length && footer && <p className={styles.footer}>{footer}</p>}
          </>
        )}
      </div>
    </>
  );
}

type RowInfo = { subtitle: ReactNode; action: ReactNode; error?: boolean };

/** Quantization and size head every model line; the rest says what state it is in. */
function modelLine(
  quantization: string | null | undefined,
  size: number | null | undefined,
  ...rest: Part[]
): ReactNode {
  return (
    <Parts items={[quantization && [quantization, "link"], size && [gb(size), "muted"], ...rest]} />
  );
}

/** A model the core already has: downloading, ready or failed. */
function localInfo(
  m: LocalModel,
  context: number | null,
  stop: (m: LocalModel) => void,
  fallbackSize: number | null = null,
): RowInfo {
  const size = m.size_bytes ?? fallbackSize;
  switch (m.status) {
    case "downloading": {
      const loaded =
        m.progress !== null && size !== null
          ? `загружено ${gbNumber(size * m.progress)} из ${gb(size)}`
          : "загрузка…";
      return {
        subtitle: modelLine(m.quantization, size, [loaded, "accent"]),
        action: (
          <ProgressRing progress={m.progress} onStop={() => stop(m)} label="Остановить загрузку" />
        ),
      };
    }
    case "ready":
      return {
        subtitle: modelLine(
          m.quantization,
          size,
          context !== null && [`контекст ${contextLabel(context)}`, "text"],
        ),
        action: (
          <Button variant="quiet" disabled className={styles.action}>
            Установлена
          </Button>
        ),
      };
    case "error":
      return { subtitle: `Ошибка загрузки: ${m.error ?? ""}`, action: null, error: true };
  }
}

function NotEnoughMemory() {
  return (
    <span className={styles.warning} role="note" aria-label="Недостаточно памяти">
      <Icon name="warning" size={15} />
      Недостаточно памяти
    </span>
  );
}
