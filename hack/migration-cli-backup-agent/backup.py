"""Filesystem-backed Home Assistant backup agent for disposable E2E only."""
from __future__ import annotations

from pathlib import Path
from typing import Any

from homeassistant.components.backup import AgentBackup, BackupNotFound, LocalBackupAgent
from homeassistant.core import HomeAssistant


async def async_get_backup_agents(hass: HomeAssistant) -> list[LocalBackupAgent]:
    """Register the fixture agent through HA's backup integration platform."""
    return [FixtureBackupAgent(Path(hass.config.path("migration-cli-backups")))]


class FixtureBackupAgent(LocalBackupAgent):
    domain = "migration_cli_backup_agent"
    name = "Migration CLI fixture"
    unique_id = "local"

    def __init__(self, root: Path) -> None:
        self._root = root
        self._root.mkdir(parents=True, exist_ok=True)

    def get_backup_path(self, backup_id: str) -> Path:
        path = self._root / f"{backup_id}.tar"
        if not path.is_file():
            raise BackupNotFound
        return path

    def get_new_backup_path(self, backup: AgentBackup) -> Path:
        return self._root / f"{backup.backup_id}.tar"

    async def async_upload_backup(self, *, open_stream, backup: AgentBackup, on_progress, **kwargs: Any) -> None:
        path = self.get_new_backup_path(backup)
        written = 0
        with path.open("wb") as output:
            async for chunk in await open_stream():
                output.write(chunk)
                written += len(chunk)
                on_progress(bytes_uploaded=written)
        (self._root / f"{backup.backup_id}.json").write_text(__import__("json").dumps(backup.as_dict()))

    async def async_download_backup(self, backup_id: str, **kwargs: Any):
        path = self.get_backup_path(backup_id)

        async def chunks():
            with path.open("rb") as stream:
                while chunk := stream.read(65536):
                    yield chunk

        return chunks()

    async def async_delete_backup(self, backup_id: str, **kwargs: Any) -> None:
        self.get_backup_path(backup_id).unlink()
        (self._root / f"{backup_id}.json").unlink(missing_ok=True)

    async def async_list_backups(self, **kwargs: Any) -> list[AgentBackup]:
        return [AgentBackup.from_dict(__import__("json").loads(path.read_text())) for path in self._root.glob("*.json")]

    async def async_get_backup(self, backup_id: str, **kwargs: Any) -> AgentBackup:
        path = self._root / f"{backup_id}.json"
        if not path.is_file():
            raise BackupNotFound
        return AgentBackup.from_dict(__import__("json").loads(path.read_text()))
