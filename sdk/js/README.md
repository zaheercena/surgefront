# JavaScript client

`sdk/js` is a private ESM package. It is not published to npm. Node 20 or newer is enough. There are no runtime dependencies.

```js
import { SurgeFront } from "./client.js";

const client = new SurgeFront({ baseURL: "http://127.0.0.1:8080", apiKey });
const joined = await client.join({ host: "shop.example.com", path: "/generate" });
```

HTTP 200 and 202 from join resolve. Other statuses throw `APIError`. Health and readiness do not send the API key. `examples/admission/join.mjs` polls until a session is admitted and does not print the token.
