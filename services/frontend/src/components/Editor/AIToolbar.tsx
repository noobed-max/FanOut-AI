"use client";

import { useState } from "react";
import type { Editor } from "@tiptap/react";
import { apiFetch } from "@/lib/api";

interface GenerateResponse {
  output: string;
}

export default function AIToolbar({ editor }: { editor: Editor }) {
  const [prompt, setPrompt] = useState("");
  const [generating, setGenerating] = useState(false);
  const [error, setError] = useState("");

  async function handleGenerate() {
    const trimmed = prompt.trim();
    if (!trimmed) return;
    setGenerating(true);
    setError("");
    try {
      // POST /posts/ai/generate — synchronous: Hermes polling happens server-side.
      // Response arrives after server-side poll completes (up to 60s).
      // Kong timeout is 90s so this won't be cut off.
      console.log(`[ai-toolbar] Generating content for prompt: "${trimmed}"`);
      const { output } = await apiFetch<GenerateResponse>("/posts/ai/generate", {
        method: "POST",
        body: JSON.stringify({ input: trimmed }),
      });

      if (output) {
        // Insert the Markdown output as a paragraph after cursor
        editor.chain().focus().insertContent(output).run();
        console.log(`[ai-toolbar] Inserted ${output.length} chars from AI`);
        setPrompt("");
      } else {
        setError("AI returned an empty response");
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : "AI generation failed";
      if (msg === "rate_limit_exceeded") {
        setError("AI rate limit reached — try again in an hour");
      } else {
        setError(`AI error: ${msg}`);
      }
      console.error("[ai-toolbar] Generation failed:", msg);
    } finally {
      setGenerating(false);
    }
  }

  return (
    <div id="ai-toolbar" className="border-b border-gray-200 bg-gray-50 px-3 py-2 space-y-2">
      {/* AI prompt row */}
      <div className="flex items-center gap-2">
        <input
          id="ai-prompt-input"
          type="text"
          placeholder="Describe what to write… (e.g. 'Write a Kafka quickstart guide')"
          value={prompt}
          onChange={(e) => setPrompt(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.shiftKey) {
              e.preventDefault();
              void handleGenerate();
            }
          }}
          disabled={generating}
          className="flex-1 text-sm border border-gray-200 rounded-lg px-3 py-1.5 focus:outline-none focus:ring-2 focus:ring-indigo-400 disabled:opacity-60 bg-white"
        />
        <button
          id="ai-generate-btn"
          onClick={() => void handleGenerate()}
          disabled={generating || !prompt.trim()}
          className="text-sm bg-indigo-600 hover:bg-indigo-700 text-white px-4 py-1.5 rounded-lg transition disabled:opacity-50 disabled:cursor-not-allowed whitespace-nowrap"
        >
          {generating ? (
            <span className="flex items-center gap-1.5">
              <span className="inline-block w-3 h-3 border-2 border-white border-t-transparent rounded-full animate-spin" />
              Generating…
            </span>
          ) : (
            "✨ AI Write"
          )}
        </button>
      </div>

      {error && (
        <p id="ai-error" role="alert" className="text-red-500 text-xs px-1">{error}</p>
      )}

      {/* Formatting toolbar */}
      <div className="flex items-center gap-1 text-sm">
        <button
          onClick={() => editor.chain().focus().toggleBold().run()}
          className={`px-2 py-1 rounded font-bold transition ${editor.isActive("bold") ? "bg-indigo-100 text-indigo-700" : "hover:bg-gray-100"}`}
          title="Bold"
          aria-label="Bold"
        >B</button>
        <button
          onClick={() => editor.chain().focus().toggleItalic().run()}
          className={`px-2 py-1 rounded italic transition ${editor.isActive("italic") ? "bg-indigo-100 text-indigo-700" : "hover:bg-gray-100"}`}
          title="Italic"
          aria-label="Italic"
        >I</button>
        <button
          onClick={() => editor.chain().focus().toggleCode().run()}
          className={`px-2 py-1 rounded font-mono text-xs transition ${editor.isActive("code") ? "bg-indigo-100 text-indigo-700" : "hover:bg-gray-100"}`}
          title="Inline code"
        >{"`"}</button>
        <button
          onClick={() => editor.chain().focus().toggleHeading({ level: 2 }).run()}
          className={`px-2 py-1 rounded transition ${editor.isActive("heading", { level: 2 }) ? "bg-indigo-100 text-indigo-700" : "hover:bg-gray-100"}`}
          title="Heading 2"
        >H2</button>
        <button
          onClick={() => editor.chain().focus().toggleBulletList().run()}
          className={`px-2 py-1 rounded transition ${editor.isActive("bulletList") ? "bg-indigo-100 text-indigo-700" : "hover:bg-gray-100"}`}
          title="Bullet list"
        >•</button>
        <button
          onClick={() => editor.chain().focus().toggleCodeBlock().run()}
          className={`px-2 py-1 rounded font-mono text-xs transition ${editor.isActive("codeBlock") ? "bg-indigo-100 text-indigo-700" : "hover:bg-gray-100"}`}
          title="Code block"
        >{"</>"}</button>
      </div>
    </div>
  );
}
