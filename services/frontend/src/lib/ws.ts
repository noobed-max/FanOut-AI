export interface Post {
  post_id: string;
  title: string;
  slug: string;
  excerpt: string;
  author_name: string;
  author_id: string;
  published_at: number;
  hashtags: string;
}

// createFeedWS — WebSocket client with exponential backoff reconnect.
// Reconnect delay: 1s → 2s → 4s → ... → 30s cap.
// Resets to 1s on successful reconnect.
export function createFeedWS(onPost: (post: Post) => void): WebSocket {
  let ws: WebSocket;
  let delay = 1000;
  let stopped = false;

  function connect() {
    if (stopped) return;
    const url = process.env.NEXT_PUBLIC_WS_URL;
    if (!url) {
      console.warn("[ws] NEXT_PUBLIC_WS_URL not set — WebSocket disabled");
      return;
    }

    ws = new WebSocket(url);

    ws.onopen = () => {
      console.log("[ws] Connected to feed WebSocket");
      delay = 1000; // reset backoff on successful connection
    };

    ws.onmessage = (e: MessageEvent) => {
      try {
        const msg = JSON.parse(e.data as string);
        if (msg.type === "new_post" && msg.post) {
          console.log("[ws] New post received:", msg.post.post_id);
          onPost(msg.post as Post);
        }
      } catch (err) {
        console.warn("[ws] Failed to parse message:", err);
      }
    };

    ws.onerror = (err) => {
      console.warn("[ws] WebSocket error:", err);
    };

    ws.onclose = (e) => {
      if (stopped) return;
      console.warn(
        `[ws] Connection closed (code=${e.code}) — reconnecting in ${delay}ms`
      );
      setTimeout(() => {
        delay = Math.min(delay * 2, 30_000); // exponential backoff, cap 30s
        connect();
      }, delay);
    };
  }

  connect();

  // Return a proxy that exposes close() to stop reconnect loop
  return {
    close() {
      stopped = true;
      if (ws) ws.close();
    },
  } as unknown as WebSocket;
}
