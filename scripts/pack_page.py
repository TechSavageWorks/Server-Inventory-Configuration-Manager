"""Pack the page for the native build, which must stay under 64 MiB.

Versions up to 3.6.43 refuse a larger update, and the page is 4.7 MB of text.
This writes it compressed beside the page, for a build with the tag packedpage
(src/app/page_packed.go). The page itself is not changed, and the packed copy
is not kept in the repository.

    python scripts/pack_page.py
    go build -tags packedpage ./src/app
"""

import gzip
from pathlib import Path

app = Path(__file__).resolve().parent.parent / "src" / "app"
data = (app / "index.html").read_bytes()
packed = gzip.compress(data, 9, mtime=0)
if gzip.decompress(packed) != data:
    raise SystemExit("The packed page does not unpack to the same bytes.")
(app / "index.html.gz").write_bytes(packed)
print(f"Page: {len(data)} bytes, packed {len(packed)}")
