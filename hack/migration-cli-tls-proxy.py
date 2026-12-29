"""Fixture-only TLS tunnel to the source HA in the same disposable Pod."""

import asyncio
import ssl


async def pipe(reader, writer):
    try:
        while chunk := await reader.read(65536):
            writer.write(chunk)
            await writer.drain()
    finally:
        writer.close()


async def handle(reader, writer):
    try:
        upstream_reader, upstream_writer = await asyncio.open_connection("127.0.0.1", 8123)
    except OSError:
        writer.close()
        return
    tasks = [
        asyncio.create_task(pipe(reader, upstream_writer)),
        asyncio.create_task(pipe(upstream_reader, writer)),
    ]
    try:
        await asyncio.wait(tasks, return_when=asyncio.FIRST_COMPLETED)
    finally:
        for task in tasks:
            task.cancel()
        await asyncio.gather(*tasks, return_exceptions=True)
        writer.close()
        upstream_writer.close()


async def main():
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain("/tls/tls.crt", "/tls/tls.key")
    server = await asyncio.start_server(handle, "0.0.0.0", 8125, ssl=context)
    async with server:
        await server.serve_forever()


asyncio.run(main())
