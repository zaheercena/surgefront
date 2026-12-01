import http from "k6/http";
import { check, sleep } from "k6";

const target = __ENV.SURGEFRONT_TARGET_URL || "http://127.0.0.1:8080/";

export const options = {
  scenarios: {
    steady: {
      executor: "constant-arrival-rate",
      rate: 20,
      timeUnit: "1s",
      duration: "30s",
      preAllocatedVUs: 10,
      maxVUs: 50,
    },
    spike: {
      executor: "constant-arrival-rate",
      rate: 100,
      timeUnit: "1s",
      duration: "10s",
      startTime: "30s",
      preAllocatedVUs: 20,
      maxVUs: 200,
    },
  },
  thresholds: {
    http_req_failed: ["rate<0.05"],
  },
};

export default function () {
  const response = http.get(target, { redirects: 0 });
  check(response, {
    "proxy answered": (res) => res.status > 0 && res.status < 500,
  });
  sleep(0.01);
}
