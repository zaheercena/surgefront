import http from "k6/http";
import { check } from "k6";

const base = __ENV.SURGEFRONT_BASE_URL || "http://127.0.0.1:8080";
const key = __ENV.SURGEFRONT_API_KEY || "";
const host = __ENV.SURGEFRONT_HOST || "shop.example.com";

export const options = {
  scenarios: {
    join: {
      executor: "constant-arrival-rate",
      rate: 50,
      timeUnit: "1s",
      duration: "20s",
      preAllocatedVUs: 20,
      maxVUs: 100,
    },
  },
  thresholds: {
    checks: ["rate>0.95"],
  },
};

export default function () {
  const response = http.post(
    `${base}/api/v1/queue/join`,
    JSON.stringify({ host, path: "/", method: "GET" }),
    {
      headers: {
        Authorization: `Bearer ${key}`,
        "Content-Type": "application/json",
      },
    },
  );
  check(response, {
    "join classified": (res) => res.status === 200 || res.status === 202 || res.status === 403 || res.status === 503,
  });
}
