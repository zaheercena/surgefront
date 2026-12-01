// Join one queue and poll until the session is admitted. The token is not printed.
// Run from this directory: node join.mjs
import { SurgeFront } from "../../sdk/js/client.js";

const client = new SurgeFront({
  baseURL: process.env.SURGEFRONT_BASE_URL,
  apiKey: process.env.SURGEFRONT_API_KEY,
});
const path = process.env.SURGEFRONT_PATH || "/generate";
const joined = await client.join({
  host: process.env.SURGEFRONT_HOST,
  path,
  method: "POST",
});
if (joined.decision === "admitted" || joined.decision === "bypass" || joined.decision === "fail_open") {
  console.log(joined.decision);
  process.exit(0);
}
if (joined.decision !== "queued") {
  console.error(joined.decision);
  process.exit(1);
}
console.log(`queued position ${joined.position}`);
const deadline = Date.now() + 120000;
for (;;) {
  const status = await client.queueStatus(joined.policy_id, joined.session_id);
  if (status.state === "admitted" || status.decision === "admitted") {
    console.log("admitted");
    process.exit(0);
  }
  if (Date.now() > deadline) {
    console.error("timed out");
    process.exit(1);
  }
  await new Promise((resolve) => setTimeout(resolve, 2000));
}
