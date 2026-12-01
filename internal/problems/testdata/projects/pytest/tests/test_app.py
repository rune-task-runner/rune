import pytest

from app import add, div


def test_add():
    assert add(1, 2) == 3


def test_ok():
    assert div(4, 2) == 2


class TestMath:
    def test_div_zero(self):
        assert div(1, 0) == 0


@pytest.mark.parametrize("a,b,want", [(1, 1, 2), (2, 2, 4)])
def test_add_table(a, b, want):
    assert add(a, b) == want
