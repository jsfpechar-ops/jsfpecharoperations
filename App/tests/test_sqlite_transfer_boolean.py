from __future__ import annotations

from scripts.sqlite_to_postgres import coerce_pg_boolean_transfer_value


def test_coerce_pg_boolean_transfer_value_none_and_literals():
    assert coerce_pg_boolean_transfer_value(None, default=False) is False
    assert coerce_pg_boolean_transfer_value(None, default=True) is True
    assert coerce_pg_boolean_transfer_value(0, default=True) is False
    assert coerce_pg_boolean_transfer_value(1, default=False) is True
    assert coerce_pg_boolean_transfer_value("0", default=True) is False
    assert coerce_pg_boolean_transfer_value("1", default=False) is True
    assert coerce_pg_boolean_transfer_value(True, default=False) is True
    assert coerce_pg_boolean_transfer_value(False, default=True) is False