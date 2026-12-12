import { Navigate, type RouteObject } from "react-router";
import ChatScreen from "../screens/chat";
import LogScreen from "../screens/log";
import McpScreen from "../screens/mcp";
import ModelsScreen from "../screens/models";
import ProvidersScreen from "../screens/providers";
import SkillsScreen from "../screens/skills";
import { Shell } from "./Shell";

export const routes: RouteObject[] = [
  {
    path: "/",
    element: <Shell />,
    children: [
      { index: true, element: <Navigate to="/chat/new" replace /> },
      { path: "chat/new", element: <ChatScreen /> },
      { path: "chat/:id", element: <ChatScreen /> },
      { path: "providers", element: <ProvidersScreen /> },
      { path: "models", element: <ModelsScreen /> },
      { path: "mcp", element: <McpScreen /> },
      { path: "skills", element: <SkillsScreen /> },
      { path: "log", element: <LogScreen /> },
      { path: "*", element: <Navigate to="/chat/new" replace /> },
    ],
  },
];
