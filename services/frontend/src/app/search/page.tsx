"use client";

import { useState, useEffect } from "react";
import { apiFetch } from "@/lib/api";
import type { Metadata } from "next";

interface SearchResult {
  PostID: string;
  Title: string;
  Slug: string;
  AuthorName: string;
  FinalScore: number;
  PublishedAt: number;
}

export default function SearchPage() {
  const [query, setQuery] = useState("");
  const [hashtag, setHashtag] = useState("");
  const [results, setResults] = useState<SearchResult[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");

  // Debounced search — fires 400ms after typing stops
  useEffect(() => {
    if (!query.trim()) {
      setResults([]);
      setError("");
      return;
    }
    const timer = setTimeout(async () => {
      setLoading(true);
      setError("");
      try {
        const params = new URLSearchParams({ q: query });
        if (hashtag.trim()) params.set("hashtag", hashtag.trim());
        const data = await apiFetch<{ results: SearchResult[] }>(`/search?${params}`);
        setResults(data.results ?? []);
        console.log(`[search] "${query}" → ${data.results?.length ?? 0} results`);
      } catch (err) {
        const msg = err instanceof Error ? err.message : "Search failed";
        console.error("[search] Error:", msg);
        setError("Search failed — please try again");
        setResults([]);
      } finally {
        setLoading(false);
      }
    }, 400); // 400ms debounce
    return () => clearTimeout(timer);
  }, [query, hashtag]);

  return (
    <div className="min-h-screen bg-gray-50">
      <header className="bg-white border-b border-gray-200 sticky top-0 z-10">
        <div className="max-w-2xl mx-auto px-4 py-4 flex items-center justify-between">
          <a href="/feed" className="text-xl font-bold text-indigo-700">QuillStack</a>
        </div>
      </header>

      <main className="max-w-2xl mx-auto px-4 py-8">
        <h1 className="text-2xl font-bold text-gray-900 mb-6">Search</h1>

        <div className="space-y-3 mb-8">
          <input
            id="search-input"
            type="search"
            placeholder="Search posts, topics, code…"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            autoFocus
            className="w-full border border-gray-300 rounded-xl px-4 py-3 text-base focus:outline-none focus:ring-2 focus:ring-indigo-500"
          />
          <input
            id="hashtag-input"
            type="text"
            placeholder="#hashtag filter (optional)"
            value={hashtag}
            onChange={(e) => setHashtag(e.target.value.replace("#", ""))}
            className="border border-gray-200 rounded-lg px-3 py-2 text-sm focus:outline-none focus:ring-2 focus:ring-indigo-400"
          />
        </div>

        {error && (
          <p id="search-error" role="alert" className="text-red-500 text-sm mb-4">{error}</p>
        )}

        {loading && (
          <p id="search-loading" className="text-gray-400 text-sm animate-pulse">Searching…</p>
        )}

        {!loading && results.length === 0 && query && (
          <p className="text-gray-400 text-sm">No results for &quot;{query}&quot;</p>
        )}

        <div id="search-results" className="space-y-3">
          {results.map((r) => (
            <div key={r.PostID} className="bg-white border border-gray-200 rounded-xl p-4 hover:shadow-sm transition">
              <a href={`/post/${r.Slug}`} className="font-semibold text-gray-900 hover:text-indigo-600">
                {r.Title}
              </a>
              <div className="flex items-center gap-2 mt-1 text-xs text-gray-400">
                <span>{r.AuthorName}</span>
                <span>·</span>
                <span>Score: {r.FinalScore?.toFixed(3)}</span>
              </div>
            </div>
          ))}
        </div>
      </main>
    </div>
  );
}
