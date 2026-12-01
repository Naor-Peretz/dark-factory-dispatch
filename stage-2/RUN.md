# Dispatch — stage 2: build and run

The service is a single Go binary (standard library only) behind a `Dockerfile`; there is
nothing to install or configure by hand.

```sh
docker build -t dispatch-s2 .
docker run -d --cpus 2 --memory 3g -e PORT=8080 -p 127.0.0.1:18080:8080 dispatch-s2
curl -s http://127.0.0.1:18080/health        # {"status":"ok"}
```

* It listens on `0.0.0.0:$PORT` (default `8080`).
* State is a journal in `$DATA_DIR` (default `/data`, inside the container). Every change is
  written and `fsync`ed before the request that made it is answered, and the journal is
  replayed on start-up, so a restart — including `docker restart --signal KILL` — loses
  nothing that was ever answered.
* Nothing is fetched at run time; the image needs no network.

To run without Docker: `go build -o dispatch . && DATA_DIR=/tmp/dispatch ./dispatch`.

Stage 2 adds, on the same image and port: couriers with a `capacity` (1–4) and a `routes` array on
every order, report and tick response; `as_of` on reads; `GET /couriers` (ops token);
`GET /console` (one self-contained page, no external requests; open it, paste the ops token,
press load). `POST /_test/import` also accepts a stage-1 export.
