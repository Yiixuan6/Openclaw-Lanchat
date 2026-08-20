import http from 'node:http';

const address = '127.0.0.1';
const port = 28789;

const server = http.createServer((request, response) => {
  if (request.method === 'GET' && request.url === '/v1/models') {
    response.writeHead(200, { 'Content-Type': 'application/json' });
    response.end(JSON.stringify({ data: [{ id: 'openclaw/lan-assistant' }] }));
    return;
  }
  if (request.method === 'POST' && request.url === '/v1/responses') {
    response.writeHead(200, {
      'Content-Type': 'text/event-stream; charset=utf-8',
      'Cache-Control': 'no-cache',
    });
    const events = [
      ['response.created', { type: 'response.created', response: { id: 'resp_qa' } }],
      ['response.output_text.delta', { type: 'response.output_text.delta', delta: '本地验收' }],
      ['response.output_text.delta', { type: 'response.output_text.delta', delta: '流式回复正常。' }],
      ['response.completed', { type: 'response.completed', response: { id: 'resp_qa' } }],
    ];
    for (const [name, data] of events) {
      response.write(`event: ${name}\ndata: ${JSON.stringify(data)}\n\n`);
    }
    response.end('data: [DONE]\n\n');
    return;
  }
  response.writeHead(404, { 'Content-Type': 'application/json' });
  response.end('{"error":"not found"}');
});

server.listen(port, address, () => {
  console.log(`QA fake OpenClaw listening on http://${address}:${port}`);
});

for (const signal of ['SIGINT', 'SIGTERM']) {
  process.on(signal, () => server.close(() => process.exit(0)));
}
