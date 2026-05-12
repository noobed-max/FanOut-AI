"use client";

import { useEditor, EditorContent } from "@tiptap/react";
import StarterKit from "@tiptap/starter-kit";
import Image from "@tiptap/extension-image";
import Placeholder from "@tiptap/extension-placeholder";
import CharacterCount from "@tiptap/extension-character-count";
import AIToolbar from "./AIToolbar";

interface Props {
  content?: object;
  onChange: (json: object) => void;
}

export default function TiptapEditor({ content, onChange }: Props) {
  const editor = useEditor({
    extensions: [
      StarterKit,
      Image.configure({ inline: false, allowBase64: false }),
      Placeholder.configure({ placeholder: "Start writing your post…" }),
      CharacterCount.configure({ limit: 50_000 }),
    ],
    content: content ?? { type: "doc", content: [] },
    onUpdate: ({ editor }) => {
      onChange(editor.getJSON());
    },
    // Prevent SSR hydration issues
    immediatelyRender: false,
  });

  if (!editor) return null;

  const charCount = editor.storage.characterCount?.characters() ?? 0;

  return (
    <div id="tiptap-wrapper" className="border border-gray-200 rounded-xl overflow-hidden bg-white">
      <AIToolbar editor={editor} />

      <EditorContent
        id="tiptap-editor"
        editor={editor}
        className="prose prose-indigo max-w-none px-5 py-4 min-h-[400px] focus:outline-none"
      />

      <div className="border-t border-gray-100 px-5 py-2 flex justify-end">
        <span className="text-xs text-gray-400">
          {charCount.toLocaleString()} / 50,000 characters
        </span>
      </div>
    </div>
  );
}
