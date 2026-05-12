"use client";

import { useEffect, useRef } from "react";
import useSWRInfinite from "swr/infinite";
import { fetcher } from "@/lib/api";
import { createFeedWS, type Post } from "@/lib/ws";

// PostCard — compact post summary
function PostCard({ post }: { post: Post }) {
  const date = new Date(post.published_at).toLocaleDateString("en-US", {
    month: "short",
    day: "numeric",
    year: "numeric",
  });
  return (
    <article
      id={`post-card-${post.post_id}`}
      className="bg-white border border-gray-200 rounded-xl p-5 hover:shadow-md transition-shadow"
    >
      <a href={`/post/${post.slug}`} className="block group">
        <h2 className="text-lg font-semibold text-gray-900 group-hover:text-indigo-600 transition-colors line-clamp-2">
          {post.title}
        </h2>
        {post.excerpt && (
          <p className="text-gray-500 text-sm mt-1 line-clamp-2">{post.excerpt}</p>
        )}
      </a>
      <div className="flex items-center gap-3 mt-3 text-xs text-gray-400">
        <span>{post.author_name}</span>
        <span>·</span>
        <span>{date}</span>
        {post.hashtags && (
          <>
            <span>·</span>
            <span className="text-indigo-500">{post.hashtags.split(",").slice(0, 3).map(h => `#${h.trim()}`).join(" ")}</span>
          </>
        )}
      </div>
    </article>
  );
}

interface FeedPage {
  posts: Post[];
  next_cursor: string | null;
}

export default function FeedPage() {
  const sentinelRef = useRef<HTMLDivElement | null>(null);

  // SWR v2 useSWRInfinite with cursor-based pagination
  const { data, size, setSize, isLoading, isValidating } = useSWRInfinite<FeedPage>(
    (index, prev: FeedPage | null) => {
      if (prev && !prev.next_cursor) return null; // reached end
      return index === 0 ? "/feed?limit=20" : `/feed?cursor=${prev!.next_cursor}&limit=20`;
    },
    fetcher,
    { revalidateOnFocus: false }
  );

  const posts = data ? data.flatMap((page) => page.posts) : [];
  const isReachingEnd = data && !data[data.length - 1]?.next_cursor;
  const isEmpty = data?.[0]?.posts.length === 0;

  // IntersectionObserver — auto-load next page when sentinel enters viewport
  useEffect(() => {
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries[0].isIntersecting && !isValidating && !isReachingEnd) {
          void setSize((s) => s + 1);
        }
      },
      { threshold: 0.1 }
    );
    if (sentinelRef.current) observer.observe(sentinelRef.current);
    return () => observer.disconnect();
  }, [isValidating, isReachingEnd, setSize]);

  // WebSocket — real-time new post notifications
  useEffect(() => {
    const ws = createFeedWS((newPost: Post) => {
      // Prepend new post to the top — SWR data is immutable; trigger revalidation
      void setSize(1); // reset to page 1 to include new post at top
    });
    return () => ws.close();
  }, [setSize]);

  return (
    <div className="min-h-screen bg-gray-50">
      <header className="bg-white border-b border-gray-200 sticky top-0 z-10">
        <div className="max-w-2xl mx-auto px-4 py-4 flex items-center justify-between">
          <h1 className="text-xl font-bold text-indigo-700">QuillStack</h1>
          <nav className="flex items-center gap-4 text-sm">
            <a href="/search" id="nav-search" className="text-gray-500 hover:text-indigo-600">Search</a>
            <a href="/dashboard" id="nav-write" className="bg-indigo-600 text-white px-4 py-1.5 rounded-lg hover:bg-indigo-700 transition">Write</a>
          </nav>
        </div>
      </header>

      <main className="max-w-2xl mx-auto px-4 py-8">
        <h2 className="text-2xl font-bold text-gray-900 mb-6">Your Feed</h2>

        {isEmpty && !isLoading && (
          <p className="text-gray-400 text-center py-12">
            No posts yet — be the first to{" "}
            <a href="/dashboard" className="text-indigo-600 hover:underline">write something</a>!
          </p>
        )}

        <div id="feed-list" className="space-y-4">
          {posts.map((post) => (
            <PostCard key={post.post_id} post={post} />
          ))}
        </div>

        {/* Infinite scroll sentinel */}
        <div ref={sentinelRef} id="feed-sentinel" className="h-8" />

        {isLoading || isValidating ? (
          <p id="feed-loading" className="text-center text-gray-400 py-4 text-sm animate-pulse">
            Loading…
          </p>
        ) : isReachingEnd ? (
          <p className="text-center text-gray-300 py-4 text-sm">
            You&apos;ve reached the end ✓
          </p>
        ) : null}
      </main>
    </div>
  );
}
