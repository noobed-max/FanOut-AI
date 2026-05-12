"use client";

import { useState } from "react";
import dynamic from "next/dynamic";
import { apiFetch } from "@/lib/api";
import { logout } from "@/lib/auth";

// Dynamic import to avoid SSR issues with Tiptap (browser-only)
const TiptapEditor = dynamic(() => import("@/components/Editor/TiptapEditor"), {
  ssr: false,
  loading: () => (
    <div className="h-64 border rounded-xl animate-pulse bg-gray-50 flex items-center justify-center text-gray-400 text-sm">
      Loading editor…
    </div>
  ),
});

interface CreatePostPayload {
  title: string;
  content: object;
  hashtags?: string;
  status: "draft" | "published";
}

export default function DashboardPage() {
  const [title, setTitle] = useState("");
  const [content, setContent] = useState<object>({ type: "doc", content: [] });
  const [hashtags, setHashtags] = useState("");
  const [saving, setSaving] = useState(false);
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");

  async function handleSave(status: "draft" | "published") {
    if (!title.trim()) {
      setError("Title is required");
      return;
    }
    setSaving(true);
    setError("");
    setMessage("");
    try {
      const payload: CreatePostPayload = {
        title: title.trim(),
        content,
        hashtags: hashtags.trim() || undefined,
        status,
      };
      const result = await apiFetch<{ post_id: string; slug: string }>(
        "/posts",
        { method: "POST", body: JSON.stringify(payload) }
      );
      console.log(`[dashboard] Post ${status}: ${result.post_id} (${result.slug})`);
      setMessage(
        status === "published"
          ? `Published! View at /post/${result.slug}`
          : "Draft saved."
      );
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Save failed";
      console.error("[dashboard] Save error:", msg);
      setError(`Failed to ${status}: ${msg}`);
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="min-h-screen bg-gray-50">
      <header className="bg-white border-b border-gray-200 sticky top-0 z-10">
        <div className="max-w-4xl mx-auto px-4 py-4 flex items-center justify-between">
          <a href="/feed" className="text-xl font-bold text-indigo-700">QuillStack</a>
          <div className="flex items-center gap-3">
            <a href="/search" className="text-sm text-gray-500 hover:text-indigo-600">Search</a>
            <button
              id="logout-btn"
              onClick={() => void logout()}
              className="text-sm text-gray-400 hover:text-red-500 transition"
            >
              Sign out
            </button>
          </div>
        </div>
      </header>

      <main className="max-w-4xl mx-auto px-4 py-8">
        <h1 className="text-2xl font-bold text-gray-900 mb-6">Write a Post</h1>

        <div className="space-y-4">
          <input
            id="post-title"
            type="text"
            placeholder="Post title…"
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            className="w-full border border-gray-300 rounded-xl px-4 py-3 text-xl font-semibold focus:outline-none focus:ring-2 focus:ring-indigo-500"
          />

          <input
            id="post-hashtags"
            type="text"
            placeholder="#hashtags (comma separated)"
            value={hashtags}
            onChange={(e) => setHashtags(e.target.value)}
            className="w-full border border-gray-200 rounded-lg px-4 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-indigo-400"
          />

          {/* Tiptap editor with AI toolbar */}
          <div id="editor-container">
            <TiptapEditor content={content} onChange={setContent} />
          </div>

          {error && (
            <div id="dashboard-error" role="alert" className="text-red-600 text-sm bg-red-50 border border-red-200 rounded-lg px-3 py-2">
              {error}
            </div>
          )}
          {message && (
            <div id="dashboard-message" role="status" className="text-green-700 text-sm bg-green-50 border border-green-200 rounded-lg px-3 py-2">
              {message}
            </div>
          )}

          <div className="flex items-center gap-3 justify-end">
            <button
              id="save-draft-btn"
              onClick={() => void handleSave("draft")}
              disabled={saving}
              className="px-5 py-2 text-sm border border-gray-300 rounded-lg hover:bg-gray-50 disabled:opacity-50 transition"
            >
              {saving ? "Saving…" : "Save draft"}
            </button>
            <button
              id="publish-btn"
              onClick={() => void handleSave("published")}
              disabled={saving}
              className="px-5 py-2 text-sm bg-indigo-600 text-white rounded-lg hover:bg-indigo-700 disabled:opacity-50 transition"
            >
              {saving ? "Publishing…" : "Publish"}
            </button>
          </div>
        </div>
      </main>
    </div>
  );
}
