"""Contract test runnable in the pinned Home Assistant container image."""
import inspect
import tempfile
import unittest
from pathlib import Path

from backup import FixtureBackupAgent


class FixtureBackupAgentTest(unittest.IsolatedAsyncioTestCase):
    async def test_download_returns_awaitable_iterator(self):
        with tempfile.TemporaryDirectory() as directory:
            agent = FixtureBackupAgent(Path(directory))
            self.assertEqual(agent.agent_id, "migration_cli_backup_agent.local")
            data = b"fixture-backup" * 10000
            (Path(directory) / "example.tar").write_bytes(data)
            download = agent.async_download_backup("example")
            self.assertTrue(inspect.isawaitable(download))
            chunks = await download
            self.assertEqual(b"".join([chunk async for chunk in chunks]), data)


if __name__ == "__main__":
    unittest.main()
