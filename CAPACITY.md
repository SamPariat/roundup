# Capacity

What a local load test showed about where Roundup runs out of room first, and
what to change before scaling. Measured on 2026-12-15; rerun it after changes
that touch the hot paths below.

## The test

- **Stack:** `make services-up` on a laptop (Docker Desktop, local Postgres).
- **Load:** a k6 script ramped from 0 to 150 virtual users over 5 minutes
  through the gateway. They logged in once, using the SMS code login that
  passkeys have since replaced, and each user sent a request about once a
  second.
  - **Traffic mix:** mostly reads: profile, squads, events, favorites and
    history lists.
  - **Writes:** RSVPs, profile updates and a few new events.
  - **Deliberate errors:** about 3% 401s and 404s.
  - **Venue requests:** a separate scenario sent exactly 100. The cache was
    warmed first, so the whole run made only 21 Google Places calls.
- **Measured by:** k6 at the client, plus the Prometheus metrics behind the
  Grafana dashboards.

## Results

The run sent 24,861 requests with no failures and no 5xx. Client p95 was
3.6 ms and the median 1.1 ms, at a peak of about 140 req/s.

| Service | Share of gateway traffic | Peak req/s | CPU per request | DB queries per request | Peak CPU | Peak RSS |
|---|---|---|---|---|---|---|
| gateway | 100% | 138 | ~0.2 ms | 0 | 3.0% of a core | 37 MiB |
| user-service | ~100% (its own routes plus membership checks) | 141 | ~0.3 ms | 1.7 | 4.2% | 35 MiB |
| event-service | 30% | 42 | ~1.5 ms | 4.8 | 6.3% | 36 MiB |
| venue-service | 10% | 13 | ~0.85 ms | 1.0 | 1.1% | 30 MiB |
| auth-service | logins only | ~0 | ~0 | ~0 | 0.1% | 29 MiB |

On average, each request to the gateway cost about 3.4 database queries
across all services. Database pools peaked at 6 of 12 open connections, in
user-service, and only 4 of about 44,000 connection acquires had to wait.

## What runs out first

The order is set by cost per request × share of traffic, not by request rate
alone.

1. **Postgres.** All four databases share one Cloud SQL instance, which
   can't scale out the way Cloud Run does.
   - At 1,000 gateway req/s the services would send it about 3,400
     queries/s.
   - Each Cloud Run instance opens its own connection pool: pgx uses 4
     connections or the number of CPUs, whichever is larger. So scaling a
     service out adds connections until a small Cloud SQL tier refuses new
     ones.
2. **event-service.** It has the highest CPU per request (about 1.5 ms) and
   the most garbage collection (about 11.7 runs/s at peak). Listing events
   runs four batched queries plus a membership call to user-service. It would
   reach Cloud Run's 60% CPU scaling trigger first, around 1,300 gateway
   req/s on one vCPU.
3. **user-service.** It is cheap per request, but almost every request
   reaches it: squad-scoped requests come once from the gateway and again as a
   membership check from event-service or venue-service. Expect it to need
   scaling around 2,000 gateway req/s.
4. **gateway.** It is cheap per request. Goroutines grow with open client
   connections (174 at 150 users), so memory is what to watch, not CPU.
5. **venue-service.** Its CPU is light. Its real limit is the Google Places
   quota and bill, so the cache hit rate matters more than its instance count.
6. **auth-service.** It only handles logins, which the gateway limits per
   client IP, so it effectively never needs scaling.

The req/s thresholds are a linear projection from one laptop run with the
same traffic mix. Read them as a ranking, not a capacity plan.

## What to change, cheapest first

- **Cache squad membership briefly in event-service and venue-service.** It
  removes about half of user-service's traffic and one network hop from every
  event and venue request. The cost: a removed member keeps access until the
  cached entry expires, so keep the TTL short.
- **Fetch an event list in one query instead of four.** It cuts
  event-service's database round trips and garbage collection, which moves it
  from first to last among the busy services.
- **Size database connections before raising instance counts.** Set
  `pool_max_conns` per service in the DSN, or put a connection pooler in front
  of Cloud SQL, so that scaling out can't exhaust its connection limit.

## Limits of this test

- **Local Postgres is much faster than Cloud SQL.** On Cloud Run every query
  crosses the network, so connections are held longer and the database
  becomes an even clearer first bottleneck.
- **The test didn't find the ceiling.** At 140 req/s nothing was near its
  limit. Find it with a stepped run against deployed beta (200 → 500 → 1,000
  users) and watch which dashboard panel turns first.
- **Server-side p95 and p99 are approximate.** Nearly every request finished
  under 5 ms, the smallest histogram bucket, so they are estimates within
  that bucket. The k6 figures are the precise ones.
- **Cloud Run behaves differently.** Cold starts and its concurrency setting
  add latency and change when instances scale, and none of that shows up
  locally.
