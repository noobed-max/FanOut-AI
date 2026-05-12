#!/bin/bash
# demo/run.sh — Start the QuillStack local demo
#
# Usage:
#   bash run.sh
#   HERMES_URL=http://127.0.0.1:8642/v1 bash run.sh
#   PORT=5001 bash run.sh

set -e
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
VENV="$SCRIPT_DIR/.venv"

# Create venv if not present
if [ ! -f "$VENV/bin/activate" ]; then
  echo "Creating virtual environment..."
  python3 -m venv "$VENV"
  source "$VENV/bin/activate"
  pip install -q flask requests flask-cors
  echo "Dependencies installed."
else
  source "$VENV/bin/activate"
fi

PORT="${PORT:-5000}"
echo ""
echo "  ✦ QuillStack AI Demo"
echo "  → http://localhost:$PORT"
echo ""

cd "$SCRIPT_DIR"
python3 app.py
