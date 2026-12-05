"""Reapply the development-only AI conversation and memory reset.

Uses only the Python standard library. PostgreSQL's cross-platform psql client
executes the same SQL as migration 0074; connection details come from PG* env.
"""

import argparse
import os
import shutil
import subprocess
import sys
from pathlib import Path


RESET_SQL = Path(__file__).resolve().parents[1] / "platform/migrations/0074_reset_ai_conversation_memory.sql"


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--execute", action="store_true", help="apply the destructive reset; otherwise show the SQL path")
    args = parser.parse_args()
    if not args.execute:
        print(RESET_SQL)
        return 0
    if not os.environ.get("PGDATABASE") or not os.environ.get("PGUSER"):
        parser.error("PGDATABASE and PGUSER must identify the target database before --execute")
    psql = shutil.which("psql")
    if not psql:
        parser.error("psql is required on PATH; set PGHOST, PGPORT, PGDATABASE and PGUSER for the target database")
    result = subprocess.run(
        [psql, "-X", "--set=ON_ERROR_STOP=1", "--single-transaction", "--file", str(RESET_SQL)],
        check=False,
    )
    return result.returncode


if __name__ == "__main__":
    sys.exit(main())
