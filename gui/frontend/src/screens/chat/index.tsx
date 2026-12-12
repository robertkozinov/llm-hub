// The chat screen (task G1). Until then: the conversation's title in the toolbar.
import { useQuery } from "@tanstack/react-query";
import { useParams } from "react-router";
import { api } from "../../api/client";
import type { ConversationDetail } from "../../api/types";
import { Placeholder } from "../Placeholder";

export default function ChatScreen() {
  const { id } = useParams();
  const { data } = useQuery({
    queryKey: ["conversations", Number(id)],
    queryFn: () => api<ConversationDetail>(`/api/conversations/${id}`),
    enabled: id !== undefined,
  });
  if (id === undefined) return <Placeholder title="Новый чат" />;
  return <Placeholder title={data?.title ?? ""} />;
}
