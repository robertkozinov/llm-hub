import { QueryClient } from "@tanstack/react-query";
import { ApiError } from "./client";

/**
 * The app makes one in main.tsx, tests one per test. Client errors (4xx) are not retried:
 * the same request gets the same answer.
 */
export function createQueryClient({ retry = true }: { retry?: boolean } = {}): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: retry
          ? (failures, error) => failures < 2 && !(error instanceof ApiError && error.status < 500)
          : false,
        refetchOnWindowFocus: false,
      },
      mutations: { retry: false },
    },
  });
}
