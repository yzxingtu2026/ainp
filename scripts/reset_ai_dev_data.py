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
RETIRED_BATCH_TABLE = "ai_memory_consolidation_batches"


def current_schema_sql() -> str:
    """Return 0074 SQL without the batch table retired by 0111."""
    sql = RESET_SQL.read_text(encoding="utf-8")
    retired = f"  {RETIRED_BATCH_TABLE},\n"
    if retired not in sql:
        raise SystemExit(f"0074 reset SQL no longer lists {RETIRED_BATCH_TABLE}")
    return sql.replace(retired, "", 1)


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
        [psql, "-X", "--set=ON_ERROR_STOP=1", "--single-transaction"],
        input=current_schema_sql(),
        text=True,
        check=False,
    )
    return result.returncode


if __name__ == "__main__":
    sys.exit(main())
