import { readFile } from "node:fs/promises";
import { createServer } from "node:http";

export async function orderProxy(port, faultFile) {
  const target = `http://127.0.0.1:${port}`;
  const server = createServer(async (request, response) => {
    try {
      const method = request.method;
      const url = new URL(request.url, target);
      const isCreate =
        method === "POST" && url.pathname === "/v1/orders/checkout";
      const headers = {};
      for (const name of ["accept", "authorization", "content-type"]) {
        if (request.headers[name]) headers[name] = request.headers[name];
      }
      const data = isCreate ? await readRequest(request) : undefined;
      const upstream = await fetch(new URL(url.pathname + url.search, target), {
        method,
        headers,
        body: data,
        signal: AbortSignal.timeout(5_000),
      });
      if (isCreate && upstream.ok) {
        const fault = await readFile(faultFile, "utf8").catch((error) => {
          if (error.code === "ENOENT") return "";
          throw error;
        });
        if (fault && JSON.parse(data).user_id === fault) {
          await upstream.arrayBuffer();
          response.destroy();
          return;
        }
      }
      const contentType = upstream.headers.get("content-type");
      response.writeHead(
        upstream.status,
        contentType ? { "content-type": contentType } : {},
      );
      response.end(Buffer.from(await upstream.arrayBuffer()));
    } catch {
      response.writeHead(502).end();
    }
  });
  await new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", resolve);
  });
  return {
    url: `http://127.0.0.1:${server.address().port}`,
    close: () => server.close(),
  };
}

async function readRequest(request) {
  const chunks = [];
  let bytes = 0;
  for await (const chunk of request) {
    bytes += chunk.length;
    if (bytes > 1024 * 1024)
      throw new Error("Order request exceeds fixture size");
    chunks.push(chunk);
  }
  return Buffer.concat(chunks);
}
