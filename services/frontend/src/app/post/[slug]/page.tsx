import type { Metadata } from "next";
import { apiFetch } from "@/lib/api";

interface PostDetail {
  post_id: string;
  title: string;
  slug: string;
  content_html?: string;
  author_name: string;
  author_id: string;
  published_at: number;
  hashtags?: string;
  view_count?: number;
}

// Next.js 15 — params is a Promise (breaking change from Next.js 14)
type PageProps = {
  params: Promise<{ slug: string }>;
};

export async function generateMetadata({ params }: PageProps): Promise<Metadata> {
  const { slug } = await params;
  try {
    const post = await apiFetch<PostDetail>(`/posts/${slug}`);
    return {
      title: `${post.title} — QuillStack`,
      description: `By ${post.author_name}`,
    };
  } catch {
    return { title: "Post — QuillStack" };
  }
}

export default async function PostPage({ params }: PageProps) {
  // Await params — required in Next.js 15
  const { slug } = await params;

  let post: PostDetail | null = null;
  let error: string | null = null;

  try {
    post = await apiFetch<PostDetail>(`/posts/${slug}`);
  } catch (err) {
    console.error(`[PostPage] Failed to load post ${slug}:`, err);
    error = "Post not found or unavailable.";
  }

  if (error || !post) {
    return (
      <div className="min-h-screen flex items-center justify-center">
        <div className="text-center">
          <h1 className="text-2xl font-bold text-gray-700 mb-2">Post Not Found</h1>
          <p className="text-gray-400 mb-4">{error}</p>
          <a href="/feed" className="text-indigo-600 hover:underline">← Back to feed</a>
        </div>
      </div>
    );
  }

  const date = new Date(post.published_at).toLocaleDateString("en-US", {
    month: "long",
    day: "numeric",
    year: "numeric",
  });

  return (
    <div className="min-h-screen bg-gray-50">
      <header className="bg-white border-b border-gray-200">
        <div className="max-w-3xl mx-auto px-4 py-4">
          <a href="/feed" className="text-indigo-600 hover:underline text-sm">← Feed</a>
        </div>
      </header>

      <main className="max-w-3xl mx-auto px-4 py-10">
        <article id="post-article">
          <h1 className="text-3xl font-bold text-gray-900 mb-3">{post.title}</h1>
          <div className="flex items-center gap-2 text-sm text-gray-400 mb-8">
            <span>By <strong className="text-gray-600">{post.author_name}</strong></span>
            <span>·</span>
            <span>{date}</span>
            {post.view_count !== undefined && (
              <>
                <span>·</span>
                <span>{post.view_count} views</span>
              </>
            )}
          </div>

          {post.hashtags && (
            <div className="flex flex-wrap gap-2 mb-6">
              {post.hashtags.split(",").map((h) => (
                <span key={h} className="text-xs bg-indigo-50 text-indigo-600 px-2 py-1 rounded-full">
                  #{h.trim()}
                </span>
              ))}
            </div>
          )}

          {/* Tiptap generateHTML output — server-rendered for SEO */}
          <div
            id="post-content"
            className="prose prose-indigo max-w-none"
            dangerouslySetInnerHTML={{ __html: post.content_html ?? "" }}
          />
        </article>
      </main>
    </div>
  );
}
