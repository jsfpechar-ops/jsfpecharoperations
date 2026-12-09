# 2150 Report — Permanent Ultra Browser CI Coverage

## Files changed
- `tests/test_ultra_pages_layout_lint_browser.py`
- `.github/workflows/ci.yml`

## Verification
- `UBYHOST_REQUIRE_BROWSER=1 pytest tests/test_ultra_pages_layout_lint_browser.py`: PASS (0 findings across all 11 Ultra routes x 3 viewports = 33 viewports).
- All touched page screenshots visually inspected at 390/768/1280 px.
