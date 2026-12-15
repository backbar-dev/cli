"""Copy the draft app schema and test inputs from a Machine checkout."""
import json
import re
from pathlib import Path
import sys

source = Path(sys.argv[1])
target = Path(__file__).resolve().parents[1] / "internal" / "manifest"
schema = (source / "backbar.schema.json").read_bytes()
# The upstream title predates the draft designation. Keep validation rules intact.
schema = schema.replace(b'"title": "backbar.yaml, version 1"', b'"title": "backbar.yaml (draft)"')
schema = schema.replace(b"Version 1 accepts only 1", b"The draft accepts only 1")
json.loads(schema)
cases = {}
for kind in ("valid", "invalid"):
    files = sorted((source / "examples" / kind).glob("*.backbar.yaml"))
    if not files:
        raise SystemExit(f"No {kind} app examples in {source}")
    for example in files:
        # Keep YAML intact, including duplicate keys.
        body = example.read_text(encoding="utf-8")
        body = body.replace("version 1 of the format", "the draft format")
        if example.name == "services.backbar.yaml":
            # Use a fictional club in the mail relay description.
            body = re.sub(r"the [a-z]+'s own mail relay", "the club's own mail relay", body)
        cases[f"{kind}/{example.name}"] = body
(target / "backbar.schema.json").write_bytes(schema)
(target / "testdata" / "examples.json").write_text(
    json.dumps(cases, indent=2, ensure_ascii=False) + "\n", encoding="utf-8"
)
