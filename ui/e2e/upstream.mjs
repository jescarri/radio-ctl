// A stand-in for SatNOGS DB and CelesTrak serving the recorded responses the
// Go tests use, so the e2e daemon exercises the real sync path offline.
import { readFileSync } from 'node:fs';
import { createServer } from 'node:http';

const port = Number(process.argv[2] ?? 18090);
const file = (p) => readFileSync(new URL(`../../internal/${p}`, import.meta.url));
const routes = {
  '/api/satellites/': ['application/json', file('satdb/testdata/satellites.json')],
  '/api/transmitters/': ['application/json', file('satdb/testdata/transmitters.json')],
};
const tle = file('orbit/testdata/amateur.tle');

createServer((req, res) => {
  const url = new URL(req.url ?? '/', 'http://x');
  if (url.pathname === '/healthz') return res.end('ok');
  const r = routes[url.pathname];
  if (r) {
    res.setHeader('Content-Type', r[0]);
    return res.end(r[1]);
  }
  if (url.pathname === '/NORAD/elements/gp.php') {
    res.setHeader('Content-Type', 'text/plain');
    return res.end(url.searchParams.get('GROUP') === 'amateur' ? tle : 'No GP data found\n');
  }
  res.statusCode = 404;
  res.end('not found');
}).listen(port, '127.0.0.1');
