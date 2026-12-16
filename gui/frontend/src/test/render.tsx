import { render } from "@testing-library/react";
import { createMemoryRouter } from "react-router";
import { App } from "../app/App";
import { createQueryClient } from "../api/queryClient";
import { routes } from "../app/routes";

/** The whole app at path, against the MSW core; a fresh cache per test. */
export function renderApp(path: string) {
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  const queryClient = createQueryClient({ retry: false });
  const result = render(<App router={router} queryClient={queryClient} />);
  return { ...result, router, queryClient };
}
