const BASE = process.env.NEXT_PUBLIC_API_URL ?? "";

// apiFetch — typed fetch wrapper with 401 → refresh → retry logic.
// All calls go through Kong Gateway. JWT is stored as httpOnly cookie,
// sent automatically via `credentials: "include"`.
export async function apiFetch<T>(
  path: string,
  options: RequestInit = {}
): Promise<T> {
  const res = await fetch(`${BASE}${path}`, {
    ...options,
    credentials: "include",
    headers: {
      "Content-Type": "application/json",
      ...options.headers,
    },
  });

  // 401 → attempt token refresh then retry original request once
  if (res.status === 401) {
    console.warn(`[api] 401 on ${path} — attempting token refresh`);
    const refreshed = await fetch(`${BASE}/auth/refresh`, {
      method: "POST",
      credentials: "include",
    });
    if (!refreshed.ok) {
      console.error("[api] Token refresh failed — redirecting to /login");
      if (typeof window !== "undefined") {
        window.location.href = "/login";
      }
      throw new Error("Session expired");
    }
    // Retry original request with refreshed token (cookie updated automatically)
    return apiFetch<T>(path, options);
  }

  if (res.status === 429) {
    throw new Error("rate_limit_exceeded");
  }

  if (!res.ok) {
    const errText = await res.text().catch(() => res.statusText);
    console.error(`[api] ${res.status} ${path}: ${errText}`);
    throw new Error(`${res.status}: ${errText}`);
  }

  // Return null body as undefined for 204 No Content
  if (res.status === 204) {
    return undefined as unknown as T;
  }

  return res.json() as Promise<T>;
}

// Typed fetcher for SWR (accepts URL string as key)
export const fetcher = <T>(url: string) => apiFetch<T>(url);
