import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "react-router";
import { api, ApiError } from "../../api/client";
import { streamEvents } from "../../api/sse";
import type {
  Conversation,
  ConversationPatch,
  MessageContent,
  Skill,
  ToolDecision,
} from "../../api/types";
import { ScreenStatusBar } from "../../app/StatusBar";
import { ScreenToolbar } from "../../app/Toolbar";
import { errorText } from "../../i18n";
import { Parts } from "../../ui/Parts";
import { ChatInfo } from "./ChatInfo";
import { AttachError, prepareFiles, type PreparedFile } from "./attachments";
import { Composer } from "./Composer";
import { forgetPromptTokens, savedPromptTokens, savePromptTokens } from "./contextUsage";
import { titleFrom } from "./format";
import {
  activity,
  applyEvent,
  endTurn,
  errorItem,
  historyItems,
  idleTurn,
  turnErrorItem,
  userItem,
  type FeedItem,
  type Turn,
} from "./turn";
import { Feed } from "./Feed";
import { TurnActivity } from "./TurnActivity";
import { ModelPicker } from "./ModelPicker";
import { NewChat } from "./NewChat";
import { skillUsageKey, useSkills } from "../../api/queries";
import { conversationsKey, useConversation, useConversations, useModels } from "./queries";
import styles from "./Chat.module.css";

function messageContent(text: string, files: PreparedFile[]): MessageContent | null {
  const typed = text.trim();
  if (files.length === 0) return typed || null;
  return [...(typed ? [{ type: "text" as const, text: typed }] : []), ...files.map((f) => f.part)];
}

type Props = {
  /** The chat to open; null — a new one, created by the first message. */
  initialId: number | null;
  /** Keeps this component (and its running turn) when a new chat gets its address. */
  chatKey: string;
};

export function Chat({ initialId, chatKey }: Props) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [id, setId] = useState(initialId);
  // Only a chat opened from its address has a history to read; a chat created here starts
  // empty and shows its turns live. Nothing is put into the cache by hand: the next opening
  // reads what the core stored.
  // The address of a new chat changes to its id without remounting: keep the first one.
  const [openedId] = useState(initialId);
  const detail = useConversation(openedId);
  const [created, setCreated] = useState<Conversation | null>(null);
  const [patched, setPatched] = useState<Conversation | null>(null);
  const list = useConversations();
  const modelsQuery = useModels();
  const models = modelsQuery.data ?? [];
  const skills = useSkills().data ?? [];

  const [draftModel, setDraftModel] = useState("");
  const [draftSkill, setDraftSkill] = useState<number | null>(null);
  const [draft, setDraft] = useState("");
  const [files, setFiles] = useState<PreparedFile[]>([]);
  const [turn, setTurn] = useState<Turn>(idleTurn);
  const [picker, setPicker] = useState(false);
  const [info, setInfo] = useState(false);
  const [attachError, setAttachError] = useState<string | null>(null);
  const abort = useRef<AbortController | null>(null);
  const keys = useRef(0);
  const fileInput = useRef<HTMLInputElement>(null);
  const scroller = useRef<HTMLDivElement>(null);
  // Follow new text only while the user is at the bottom; scrolled up, the feed stays put.
  const atBottom = useRef(true);
  const nextKey = () => `live-${keys.current++}`;

  const listed = list.data?.find((c) => c.id === id);
  const base = detail.data ?? created;
  const chat: Conversation | undefined = base ? { ...base, ...listed, ...patched } : undefined;
  const model = chat?.model ?? (draftModel || list.data?.[0]?.model || models[0]?.id || "");
  const skillId = chat ? chat.skill_id : draftSkill;
  const skill = skills.find((s) => s.id === skillId);
  const modelInfo = models.find((m) => m.id === model);

  const history = useMemo(() => historyItems(detail.data?.messages ?? []), [detail.data]);
  const loadError = detail.error;
  const items: FeedItem[] = useMemo(
    () => [...history, ...(loadError ? [errorItem("load-error", loadError)] : []), ...turn.items],
    [history, loadError, turn.items],
  );
  const firstUser = items.find((it) => it.kind === "user");
  const title =
    id === null
      ? "Новый чат"
      : (chat?.title ?? (firstUser?.kind === "user" ? firstUser.text.slice(0, 60) : ""));
  const awaitingApproval = items.some((it) => it.kind === "tool" && it.approvalStep !== null);

  const promptTokens = turn.usage?.prompt_tokens ?? (id === null ? null : savedPromptTokens(id));
  const contextPercent =
    promptTokens !== null && modelInfo?.context_length
      ? Math.round((promptTokens / modelInfo.context_length) * 100)
      : null;

  // Abandoning the screen closes the stream: the core stops the turn (api.md section 5).
  useEffect(() => () => abort.current?.abort(), []);

  // A chat that is gone keeps no context number behind.
  useEffect(() => {
    if (openedId !== null && loadError instanceof ApiError) {
      if (loadError.code === "conversation_not_found") forgetPromptTokens(openedId);
    }
  }, [openedId, loadError]);

  useLayoutEffect(() => {
    const el = scroller.current;
    if (el && atBottom.current) el.scrollTop = el.scrollHeight;
  }, [items]);

  const stop = useCallback(() => abort.current?.abort(), []);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.metaKey && !e.shiftKey && !e.altKey && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setPicker((open) => !open);
      } else if (e.key === "Escape") {
        // An open list takes Escape first; only then it stops the turn.
        if (picker) setPicker(false);
        else if (info) setInfo(false);
        else if (turn.running) stop();
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [turn.running, stop, picker, info]);

  const refreshList = () =>
    queryClient.invalidateQueries({ queryKey: conversationsKey, exact: true });
  // The skills screen counts the chats of each skill.
  const refreshSkillUsage = () => queryClient.invalidateQueries({ queryKey: skillUsageKey });

  const patchChat = async (target: number, change: ConversationPatch) => {
    const updated = await api<Conversation>(`/api/conversations/${target}`, {
      method: "PATCH",
      json: change,
    });
    setPatched(updated);
    void refreshList();
    if ("skill_id" in change) void refreshSkillUsage();
  };

  const patch = (change: ConversationPatch) =>
    id === null ? Promise.resolve() : patchChat(id, change);

  const showError = (e: unknown) =>
    setTurn((t) => ({ ...t, items: [...t.items, errorItem(nextKey(), e)] }));
  const showTurnError = (e: unknown) =>
    setTurn((t) => ({ ...t, items: [...t.items, turnErrorItem(nextKey(), e)] }));

  const pickModel = (next: string) => {
    if (id === null) setDraftModel(next);
    else void patch({ model: next }).catch(showError);
  };

  const pickSkill = (next: Skill | null) => {
    if (id === null) setDraftSkill(next?.id ?? null);
    else void patch({ skill_id: next?.id ?? null }).catch(showError);
  };

  const attach = (list: FileList) => {
    const attached = files.reduce((sum, f) => sum + f.bytes, 0);
    prepareFiles([...list], attached).then(
      (prepared) => {
        setAttachError(null);
        setFiles((f) => [...f, ...prepared]);
      },
      (e: unknown) => setAttachError(e instanceof AttachError ? e.message : errorText(e)),
    );
  };

  const send = async () => {
    const content = messageContent(draft, files);
    if (content === null || turn.running) return;
    const [sentText, sentFiles] = [draft, files];
    const userKey = nextKey();
    setDraft("");
    setFiles([]);
    setAttachError(null);
    setTurn((t) => ({
      ...t,
      running: true,
      startedAt: Date.now(),
      calls: 0,
      completionTokens: 0,
      items: [...t.items, userItem(userKey, content)],
    }));
    const controller = new AbortController();
    abort.current = controller;
    let started = false;
    let createdNow = false;
    try {
      let target = id;
      if (target === null) {
        const made = await api<Conversation>("/api/conversations", {
          method: "POST",
          json: { model, skill_id: draftSkill, source: "gui" },
        });
        target = made.id;
        createdNow = true;
        setCreated(made);
        setId(made.id);
        void refreshList();
        if (made.skill_id !== null) void refreshSkillUsage();
        void navigate(`/chat/${made.id}`, { state: { chatKey } });
      }
      const events = streamEvents(
        `/api/conversations/${target}/messages`,
        { content },
        controller.signal,
      );
      for await (const event of events) {
        if (!started) {
          started = true;
          // The core never names a chat: a new one is named after its first message, once
          // the core has taken that message.
          const title = titleFrom(sentText);
          if (createdNow && title) void patchChat(target, { title }).catch(showError);
          else void refreshList();
        }
        if (event.type === "message.end" && event.usage) {
          savePromptTokens(target, event.usage.prompt_tokens);
        }
        const key = nextKey();
        setTurn((t) => applyEvent(t, event, key));
      }
    } catch (e) {
      if (controller.signal.aborted) {
        // Stopped by the user: what came stays, nothing to report.
      } else if (!started && e instanceof ApiError && e.status !== 200) {
        // The core did not take the message: it goes back into the input.
        setDraft(sentText);
        setFiles(sentFiles);
        setTurn((t) => ({ ...t, items: t.items.filter((it) => it.key !== userKey) }));
        showTurnError(e);
      } else {
        showTurnError(e);
      }
    } finally {
      abort.current = null;
      setTurn(endTurn);
      void refreshList();
    }
  };

  const decide = useCallback(async (item: FeedItem & { kind: "tool" }, decision: ToolDecision) => {
    await api<unknown>(`/api/tool-calls/${item.callId}/decision`, {
      method: "POST",
      json: { decision },
    });
    // "always" also makes the tool allowed: the core does it with the decision.
    setTurn((t) => ({
      ...t,
      items: t.items.map((it) =>
        it.kind === "tool" && it.callId === item.callId ? { ...it, approvalStep: null } : it,
      ),
    }));
  }, []);

  const isNew = id === null && items.length === 0;
  const doing = activity(turn);
  const openSkills = () => setDraft("/");

  return (
    <div className={styles.chat} data-new={isNew || undefined}>
      <ScreenToolbar
        title={title}
        actions={
          <>
            <ModelPicker
              models={models}
              loading={modelsQuery.isPending}
              value={model}
              onChange={pickModel}
              open={picker}
              onOpenChange={setPicker}
            />
            {chat && <ChatInfo chat={chat} model={modelInfo} open={info} onOpenChange={setInfo} />}
          </>
        }
      />
      {isNew ? (
        <NewChat
          skill={skills[0]}
          onSkill={openSkills}
          onFile={() => fileInput.current?.click()}
          onModel={() => setPicker(true)}
        />
      ) : (
        <div
          ref={scroller}
          className={styles.scroll}
          onScroll={(e) => {
            const el = e.currentTarget;
            atBottom.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
          }}
        >
          <Feed items={items} turnTokens={turn.completionTokens} onDecide={decide}>
            {doing && <TurnActivity activity={doing} startedAt={turn.startedAt} />}
          </Feed>
        </div>
      )}
      <Composer
        value={draft}
        onChange={setDraft}
        files={files}
        onAttach={attach}
        onDetach={(i) => setFiles((f) => f.filter((_, j) => j !== i))}
        fileInput={fileInput}
        attachError={attachError}
        skills={skills}
        skill={skill}
        onPickSkill={pickSkill}
        running={turn.running}
        awaitingApproval={awaitingApproval}
        onSend={() => void send()}
        onStop={stop}
      />
      {id !== null && (
        <ScreenStatusBar>
          <span className={styles.status}>
            <Parts
              items={[
                [model.split("/")[0], "text"],
                contextPercent !== null && [`контекст ${contextPercent}%`, "muted"],
                skill && [`/${skill.name}`, "skill"],
                turn.running && turn.calls > 0 && ["агентный режим", "warning"],
              ]}
            />
          </span>
          <span className={`${styles.status} ${styles.shortcut}`}>
            {turn.running ? "Esc остановить" : "↩ отправить"}
          </span>
        </ScreenStatusBar>
      )}
    </div>
  );
}
