import { useLocation, useParams } from "react-router";
import { Chat } from "./Chat";

/**
 * A new chat gets its address after the first message; the location state carries the same key
 * then, so the screen (and the turn it is streaming) stays mounted. Any other move — another
 * chat, «Новый чат» again — gets a fresh screen.
 */
export default function ChatScreen() {
  const { id } = useParams();
  const location = useLocation();
  const carried = (location.state as { chatKey?: string } | null)?.chatKey;
  const chatKey = carried ?? (id === undefined ? `new:${location.key}` : `chat:${id}`);
  const parsed = id === undefined ? null : Number(id);
  return (
    <Chat
      key={chatKey}
      chatKey={chatKey}
      initialId={parsed !== null && Number.isInteger(parsed) ? parsed : null}
    />
  );
}
