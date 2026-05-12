const BASE = process.env.NEXT_PUBLIC_API_URL ?? "";

export interface AuthResponse {
  access_token: string;
  refresh_token?: string;
  user_id?: string;
}

// login — sends credentials to auth-service via Kong.
// Auth-service sets httpOnly cookie on success — browser handles automatically.
export async function login(email: string, password: string): Promise<AuthResponse> {
  const res = await fetch(`${BASE}/auth/login`, {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ email, password }),
  });
  if (!res.ok) {
    const err = await res.text().catch(() => "login failed");
    console.error(`[auth] Login failed (${res.status}): ${err}`);
    throw new Error(err || "Login failed");
  }
  return res.json();
}

// register — creates account then logs in.
export async function register(
  username: string,
  email: string,
  password: string
): Promise<AuthResponse> {
  const res = await fetch(`${BASE}/auth/register`, {
    method: "POST",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ username, email, password }),
  });
  if (!res.ok) {
    const err = await res.text().catch(() => "registration failed");
    console.error(`[auth] Register failed (${res.status}): ${err}`);
    throw new Error(err || "Registration failed");
  }
  return res.json();
}

// logout — clears server-side session + httpOnly cookie.
export async function logout(): Promise<void> {
  try {
    await fetch(`${BASE}/auth/logout`, {
      method: "POST",
      credentials: "include",
    });
  } catch (err) {
    console.warn("[auth] Logout request failed:", err);
    // Continue to redirect even if request fails
  }
  if (typeof window !== "undefined") {
    window.location.href = "/login";
  }
}
