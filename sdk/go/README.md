# Go client

Module `github.com/zaheercena/surgefront/sdk/go`. It calls the control and admission API. The reverse proxy does not import it.

```go
client, err := surgefront.New("http://127.0.0.1:8080", apiKey)
joined, err := client.Join(ctx, surgefront.JoinRequest{Host: "shop.example.com", Path: "/generate"})
```

`Join` returns HTTP 200 and 202 as `Admission`. Other statuses are `*APIError`. `Ready` returns the document and an error when the status is 503. Health and readiness do not send the API key. `Do` covers the rest of `/api/v1` without a typed method for every record. The token field is a credential. Do not log it.

`examples/admission` builds against this module with a `replace` directive. The module is not published.
