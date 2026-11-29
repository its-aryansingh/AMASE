Proxy `/api` to a live `amase serve` backend in Vite dev mode by setting `AMASE_URL` and `AMASE_TOKEN`:
`AMASE_URL=http://127.0.0.1:7357 AMASE_TOKEN=<token> npm run dev`
Vite rewrites `Host`/`Origin` and injects `Authorization` server-side so the token never reaches the browser.
