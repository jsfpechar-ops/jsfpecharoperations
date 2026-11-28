from __future__ import annotations

import re
from pathlib import Path

ALLOY_CONFIG_PATH = (
    Path(__file__).resolve().parents[2]
    / "deploy"
    / "lightsail"
    / "monitoring"
    / "config.alloy"
)

BLOCK_RE = re.compile(r'^([A-Za-z_][A-Za-z0-9_.]*)\s+"([^"]+)"\s*\{', re.MULTILINE)
VALID_LABEL_RE = re.compile(r"^[A-Za-z_][A-Za-z0-9_]*$")


def test_alloy_component_labels_are_valid_identifiers() -> None:
    text = ALLOY_CONFIG_PATH.read_text(encoding="utf-8")
    blocks = BLOCK_RE.findall(text)

    assert len(blocks) >= 6, f"Expected at least 6 Alloy component blocks, found {len(blocks)}"
    for component, label in blocks:
        assert VALID_LABEL_RE.match(label), (
            f'Invalid Alloy block label "{label}" on component "{component}"'
        )


def test_alloy_go_scrape_preserves_job_label() -> None:
    text = ALLOY_CONFIG_PATH.read_text(encoding="utf-8")
    match = re.search(
        r'^prometheus\.scrape\s+"ubyhost_go"\s*\{(.*?)^\}',
        text,
        re.MULTILINE | re.DOTALL,
    )
    assert match is not None, 'Missing prometheus.scrape "ubyhost_go" block'
    assert '"job" = "ubyhost-go"' in match.group(1)
