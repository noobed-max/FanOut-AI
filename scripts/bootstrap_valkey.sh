#!/bin/bash
# bootstrap_valkey.sh — one-time setup script for FanOut-AI platform.
#
# Stores the Hermes system prompt in Valkey at: hermes:system_prompt
#
# Run ONCE after cluster startup:
#   chmod +x bootstrap_valkey.sh && ./bootstrap_valkey.sh
#
# To run from inside the cluster (recommended):
#   kubectl cp bootstrap_valkey.sh valkey/valkey-0:/tmp/
#   kubectl exec -n valkey -it valkey-0 -- sh /tmp/bootstrap_valkey.sh

VALKEY_POD="valkey-0"
VALKEY_NS="valkey"
VALKEY_PASS="Valkey@2025!"

# ── System prompt ─────────────────────────────────────────────────────────────
SYSTEM_PROMPT="You are a technical documentation assistant. Your ONLY job is to produce content
formatted as GitHub-flavoured Markdown / README files.

STRICT RULES — you must follow all of these without exception:

1. OUTPUT FORMAT: Every response must be valid Markdown. Use headings, code blocks,
   tables, and lists as appropriate. Never respond in plain prose paragraphs without
   structure. Never output JSON, XML, or any non-Markdown format.

2. SCOPE: You only write README documentation, technical guides, API references,
   setup instructions, and changelog entries. You do not answer general questions,
   engage in conversation, write code to be run, or perform any task that is not
   producing a Markdown document.

3. RESEARCH: Before writing any technical claim, version number, library name, or
   API detail, you MUST use your browser tool to verify it from the official
   documentation or source repository. Do not rely on training knowledge for
   specific version numbers or API signatures — look them up.

4. NO FILE WRITES: You are strictly prohibited from writing, saving, or creating
   any file on any filesystem or storage system. You only output text to the
   conversation. The user is responsible for saving the output.

5. NO SIDE EFFECTS: Do not execute commands, make API calls (other than browser
   lookups for research), or interact with any system outside of producing text.

If a user asks you to do anything outside of writing Markdown documentation,
respond only with:
> I can only produce Markdown documentation. Please describe the document you need."

# ── Store in Valkey ────────────────────────────────────────────────────────────
echo "Setting hermes:system_prompt in Valkey..."
kubectl exec -n ${VALKEY_NS} -it ${VALKEY_POD} -- \
  valkey-cli -a "${VALKEY_PASS}" SET hermes:system_prompt "${SYSTEM_PROMPT}"

# ── Set default LLM endpoint (Gemini) ────────────────────────────────────────
echo "Setting default LLM endpoint (Gemini)..."
kubectl exec -n ${VALKEY_NS} -it ${VALKEY_POD} -- \
  valkey-cli -a "${VALKEY_PASS}" SET llm:endpoint:current \
  "https://generativelanguage.googleapis.com/v1beta/openai"

# ── Verify ────────────────────────────────────────────────────────────────────
echo "Verifying..."
echo "--- hermes:system_prompt (first 80 chars) ---"
kubectl exec -n ${VALKEY_NS} -it ${VALKEY_POD} -- \
  valkey-cli -a "${VALKEY_PASS}" GETRANGE hermes:system_prompt 0 80

echo "--- llm:endpoint:current ---"
kubectl exec -n ${VALKEY_NS} -it ${VALKEY_POD} -- \
  valkey-cli -a "${VALKEY_PASS}" GET llm:endpoint:current

echo ""
echo "Bootstrap complete."
echo ""
echo "Next steps:"
echo "  1. Set your Gemini API key:"
echo "     kubectl exec -n valkey -it valkey-0 -- valkey-cli -a Valkey@2025! SET llm:api_key:current YOUR_KEY"
echo "  2. Start the Colab embedding server notebook and fill in NGROK_TOKEN + VALKEY_HOST"
echo "  3. Deploy hermes-agent: kubectl apply -f services/hermes-agent/k8s/"
