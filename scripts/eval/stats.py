"""Exact interval and summary helpers for the measured evaluation (design §35.4).

Standard library only, so the harness runs with any Python 3.11+.
"""

from __future__ import annotations

import math
from collections.abc import Sequence


def _binom_cdf(k: int, n: int, p: float) -> float:
    """P(X <= k) for X ~ Binomial(n, p)."""
    if k < 0:
        return 0.0
    if k >= n:
        return 1.0
    return math.fsum(math.comb(n, i) * p**i * (1 - p) ** (n - i) for i in range(k + 1))


def _bisect(f, lo: float, hi: float) -> float:
    """Root of a monotone f on [lo, hi] to well below the 0.1% we print."""
    for _ in range(200):
        mid = (lo + hi) / 2
        if f(mid) > 0:
            lo = mid
        else:
            hi = mid
    return (lo + hi) / 2


def clopper_pearson(k: int, n: int, confidence: float = 0.95) -> tuple[float, float]:
    """Two-sided exact (Clopper-Pearson) interval for k successes in n trials."""
    if n <= 0:
        raise ValueError("n must be positive")
    if not 0 <= k <= n:
        raise ValueError(f"k must be in [0, n], got k={k}, n={n}")
    alpha = 1 - confidence
    lower = (
        0.0
        if k == 0
        else _bisect(lambda p: alpha / 2 - (1 - _binom_cdf(k - 1, n, p)), 0.0, 1.0)
    )
    upper = (
        1.0 if k == n else _bisect(lambda p: _binom_cdf(k, n, p) - alpha / 2, 0.0, 1.0)
    )
    return lower, upper


def rate(k: int, n: int) -> str:
    """'k of n (x%, 95% CI lo%-hi%)', the only form a rate is reported in."""
    lo, hi = clopper_pearson(k, n)
    return f"{k} of {n} ({100 * k / n:.0f}%, 95% CI {100 * lo:.1f}% to {100 * hi:.1f}%)"


def median(values: Sequence[float]) -> float:
    if not values:
        raise ValueError("median of no values")
    s = sorted(values)
    mid = len(s) // 2
    return s[mid] if len(s) % 2 else (s[mid - 1] + s[mid]) / 2


def timing(values: Sequence[float]) -> str:
    """n, median, min, max. Never 'p95': that needs n >= 20 (§35.4) and is not printed here."""
    return f"n = {len(values)}, median {median(values):.1f} s, min {min(values):.1f} s, max {max(values):.1f} s"
