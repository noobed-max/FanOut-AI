import { redirect } from "next/navigation";

// Root page — redirect to feed for authenticated users.
// Middleware handles unauthenticated redirect to /login.
export default function Home() {
  redirect("/feed");
}
