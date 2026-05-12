// GET /api/health — K8s readiness probe target.
// Returns 200 with JSON body on every request.
// Kong does NOT proxy this — it's served directly by Next.js.
export async function GET(): Promise<Response> {
  return Response.json({
    status: "ok",
    service: "frontend",
    ts: Date.now(),
  });
}
