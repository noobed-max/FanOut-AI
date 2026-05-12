import { NextRequest, NextResponse } from "next/server";

// Public paths — no authentication required
const PUBLIC_PATHS = ["/login", "/register", "/post"];

// Route protection proxy (Next.js 16+ uses "proxy" convention instead of "middleware").
// Checks for `access_token` cookie (httpOnly, set by auth-service).
// Redirects unauthenticated users to /login.
// Note: request.cookies is synchronous in proxy/middleware context.
export function proxy(req: NextRequest): NextResponse {
  const token = req.cookies.get("access_token");
  const { pathname } = req.nextUrl;

  const isPublic = PUBLIC_PATHS.some((p) => pathname.startsWith(p));

  // Public paths — let through regardless of auth state
  if (isPublic) {
    return NextResponse.next();
  }

  // No token on protected route — redirect to /login
  if (!token) {
    const loginUrl = new URL("/login", req.url);
    loginUrl.searchParams.set("from", pathname);
    console.log(`[proxy] Unauthenticated access to ${pathname} — redirecting to /login`);
    return NextResponse.redirect(loginUrl);
  }

  // Authenticated — pass through with pathname header
  const response = NextResponse.next();
  response.headers.set("x-pathname", pathname);
  return response;
}

export const config = {
  // Match all routes except Next.js internals and static files
  matcher: ["/((?!_next/static|_next/image|favicon.ico|icons|images).*)"],
};
