"""Disposable filesystem backup agent used only by the migration CLI E2E fixture."""

from __future__ import annotations

from homeassistant.core import HomeAssistant
from homeassistant.helpers.typing import ConfigType


async def async_setup(_: HomeAssistant, __: ConfigType) -> bool:
    """Load the fixture integration configured in configuration.yaml."""
    return True
