#!/usr/bin/env python3
"""Refresh the vendored LiteLLM catalog with a size bounded, valid JSON snapshot."""
import json
import pathlib
import urllib.request

URL = 'https://cdn.jsdelivr.net/gh/BerriAI/litellm@main/model_prices_and_context_window.json'
TARGET = pathlib.Path(__file__).with_name('litellm.json')
with urllib.request.urlopen(URL, timeout=30) as response:
    data = response.read(16 * 1024 * 1024 + 1)
if len(data) > 16 * 1024 * 1024:
    raise SystemExit('LiteLLM catalog exceeds 16 MiB')
catalog = json.loads(data)
if not isinstance(catalog, dict) or len(catalog) < 1000:
    raise SystemExit('LiteLLM catalog is incomplete')
TARGET.write_bytes(data)
print(f'Updated {TARGET}: {len(catalog)} models')
