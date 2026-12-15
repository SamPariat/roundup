// traffic.js sends a steady, realistic mix of requests through the gateway so
// the Grafana dashboards (request rate, latency, errors, Loki request logs)
// fill with data. It logs in once, reuses one "Load test" squad and a few
// events in it, then each VU loops over a weighted pick of read-heavy calls,
// a few writes and ~3% deliberate 401/404s.
//
// ZERO Google Places calls, by design: Places is billed per call, so this
// script never touches anything that can reach it. That rules out venue search
// and detail (/venues, /venues/:placeID), nominations, adding favorites,
// recording history, and the voting/start/close transitions. Listing a squad's
// favorites, history and events is safe because the squad has no saved
// venues, so there are no photos to look up. Proof: venue-service's
// cache_lookups_total misses for nearby/detail/photo do not grow during a run.
//
// Run (stack up via `make services-up`):
//   make load-test                       10 VUs for 5m
//   make load-test VUS=20 DURATION=10m   heavier or longer
// or directly:
//   docker run --rm --network roundup-monorepo_default \
//     -v "$PWD/loadtest:/scripts:ro" -e OTP_CODE=<beta OTP_DEV_CODE> \
//     grafana/k6:2.4.0 run /scripts/traffic.js
//
// Env: OTP_CODE (required, auth-service's beta OTP_DEV_CODE), BASE_URL
// (default http://gateway:8080), PHONE (fixed so reruns reuse one user),
// VUS (default 10), DURATION (steady phase, default 5m).

import http from 'k6/http';
import { check, fail, sleep } from 'k6';

const BASE_URL = __ENV.BASE_URL || 'http://gateway:8080';
const API = `${BASE_URL}/api/v1`;
const PHONE = __ENV.PHONE || '+919990000001';
const OTP_CODE = __ENV.OTP_CODE;
const VUS = Number(__ENV.VUS || 10);
const DURATION = __ENV.DURATION || '5m';

const RAMP_UP = '30s';
const RAMP_DOWN = '15s';
const GRACEFUL_STOP = '5s';

// Token expiry. Access tokens live 15m (auth-service ACCESS_TOKEN_TTL) and
// the simplest correct rule is to not outlive the one we get in setup: runs
// longer than MAX_RUN are refused up front, leaving a minute for setup and
// slack. Refreshing is not simpler: refresh tokens rotate and a reused one
// revokes the whole session, yet k6 VUs share no mutable state, so ten VUs
// cannot share one; per-VU logins would hit auth-service's 3 codes per phone
// per 15m and the gateway's 20 /auth calls per IP per 15m.
const MAX_RUN = '14m';

const SQUAD_NAME = 'Load test';
const DEFAULT_USER_NAME = 'Load Tester';
const SEED_EVENT_COUNT = 3;
const PAGE_LIMIT = 100;
const EVENT_TYPES = ['DRINKS', 'DINING', 'BOTH'];
const RSVP_STATUSES = ['GOING', 'MAYBE', 'NOT_GOING'];
const CLOSED_STATUS = 'CLOSED';

// Events start far ahead so no voting deadline passes mid-run and the
// scheduler leaves them in DRAFT, where RSVPs and edits keep working.
const EVENT_STARTS_IN_DAYS = 30;
const VOTING_CLOSES_DAYS_BEFORE = 1;
const MS_PER_DAY = 24 * 60 * 60 * 1000;

// Each VU creates at most this many events per run, so reruns grow the
// database by at most VUS * MAX_EVENTS_CREATED_PER_VU rows.
const MAX_EVENTS_CREATED_PER_VU = 2;

// Think time between iterations: ~1s average gives ~10 req/s at 10 VUs.
const THINK_MIN_SECONDS = 0.5;
const THINK_MAX_SECONDS = 1.5;

const STATUS = { OK: 200, CREATED: 201, ACCEPTED: 202, UNAUTHORIZED: 401, NOT_FOUND: 404, TOO_MANY: 429 };

const DURATION_UNITS_MS = { ms: 1, s: 1000, m: 60 * 1000, h: 60 * 60 * 1000 };

export const options = {
  scenarios: {
    traffic: {
      executor: 'ramping-vus',
      startVUs: 0,
      stages: [
        { duration: RAMP_UP, target: VUS },
        { duration: DURATION, target: VUS },
        { duration: RAMP_DOWN, target: 0 },
      ],
      gracefulRampDown: GRACEFUL_STOP,
      gracefulStop: GRACEFUL_STOP,
    },
  },
  thresholds: {
    // Deliberate 401/404s pass their expected status to responseCallback, so
    // they do not count as failures here.
    http_req_failed: ['rate<0.01'],
    'http_req_duration{expected_response:true}': ['p(95)<500'],
    checks: ['rate>0.99'],
  },
};

// Weighted traffic mix; weights add up to 100 so each reads as a percentage.
const ACTIONS = [
  { weight: 25, run: getMe },
  { weight: 15, run: listSquads },
  { weight: 10, run: getSquad },
  { weight: 15, run: listEvents },
  { weight: 10, run: getEvent },
  { weight: 5, run: setRSVP },
  { weight: 5, run: updateMe },
  { weight: 5, run: listFavorites },
  { weight: 5, run: listHistory },
  { weight: 2, run: createEventCapped },
  { weight: 2, run: getWithoutToken },
  { weight: 1, run: getUnknownRoute },
];
const TOTAL_WEIGHT = ACTIONS.reduce((sum, a) => sum + a.weight, 0);

// Per VU: each VU runs in its own JS runtime.
let eventsCreated = 0;

export function setup() {
  checkRunFitsToken();

  if (!OTP_CODE) {
    fail('OTP_CODE is not set: pass auth-service\'s beta OTP_DEV_CODE');
  }

  const token = login();
  const me = body(api('GET', '/users/me', '/api/v1/users/me', { token }));
  const squadID = findOrCreateSquad(token);

  return {
    token,
    squadID,
    eventIDs: ensureEvents(token, squadID),
    userName: me.name || DEFAULT_USER_NAME,
  };
}

export default function (data) {
  pickAction().run(data);
  sleep(THINK_MIN_SECONDS + Math.random() * (THINK_MAX_SECONDS - THINK_MIN_SECONDS));
}

function getMe(data) {
  api('GET', '/users/me', '/api/v1/users/me', { token: data.token });
}

// Sends the current name back: exercises the write path without changing data.
function updateMe(data) {
  api('PATCH', '/users/me', '/api/v1/users/me', { token: data.token, payload: { name: data.userName } });
}

function listSquads(data) {
  api('GET', '/squads', '/api/v1/squads', { token: data.token });
}

function getSquad(data) {
  api('GET', `/squads/${data.squadID}`, '/api/v1/squads/:squadID', { token: data.token });
}

function listEvents(data) {
  api('GET', `/squads/${data.squadID}/events`, '/api/v1/squads/:squadID/events', { token: data.token });
}

function getEvent(data) {
  api('GET', `/events/${randomItem(data.eventIDs)}`, '/api/v1/events/:eventID', { token: data.token });
}

function setRSVP(data) {
  api('PUT', `/events/${randomItem(data.eventIDs)}/rsvp`, '/api/v1/events/:eventID/rsvp', {
    token: data.token,
    payload: { status: randomItem(RSVP_STATUSES) },
  });
}

function listFavorites(data) {
  api('GET', `/squads/${data.squadID}/favorites`, '/api/v1/squads/:squadID/favorites', { token: data.token });
}

function listHistory(data) {
  api('GET', `/squads/${data.squadID}/history`, '/api/v1/squads/:squadID/history', { token: data.token });
}

// Falls back to listing once this VU has used its creation budget.
function createEventCapped(data) {
  if (eventsCreated >= MAX_EVENTS_CREATED_PER_VU) {
    listEvents(data);

    return;
  }

  eventsCreated++;
  createEvent(data.token, data.squadID, `Load test ${__VU}-${__ITER}`);
}

function getWithoutToken() {
  api('GET', '/users/me', '/api/v1/users/me (no token)', { expected: STATUS.UNAUTHORIZED });
}

function getUnknownRoute(data) {
  api('GET', '/does-not-exist', '/api/v1/does-not-exist', { token: data.token, expected: STATUS.NOT_FOUND });
}

function checkRunFitsToken() {
  const total = [RAMP_UP, DURATION, RAMP_DOWN, GRACEFUL_STOP].reduce((sum, d) => sum + durationMs(d), 0);
  if (total > durationMs(MAX_RUN)) {
    fail(`run is ${total / DURATION_UNITS_MS.s}s but must fit in ${MAX_RUN}: the access token from setup ` +
      'expires after 15m and is not refreshed; lower DURATION');
  }
}

function login() {
  const requested = api('POST', '/auth/otp/request', '/api/v1/auth/otp/request', {
    payload: { phone: PHONE },
    expected: STATUS.ACCEPTED,
  });
  if (requested.status === STATUS.TOO_MANY) {
    fail('OTP request rate limited (3 codes per phone and 20 /auth calls per IP per 15m): wait or set PHONE');
  }
  if (requested.status !== STATUS.ACCEPTED) {
    fail(`OTP request failed with ${requested.status}: ${requested.body}`);
  }

  const verified = api('POST', '/auth/otp/verify', '/api/v1/auth/otp/verify', {
    payload: { phone: PHONE, code: OTP_CODE },
  });
  if (verified.status === STATUS.UNAUTHORIZED) {
    fail('OTP_CODE rejected: pass the OTP_DEV_CODE of the running auth-service (beta only)');
  }
  if (verified.status !== STATUS.OK) {
    fail(`OTP verify failed with ${verified.status}: ${verified.body}`);
  }

  return body(verified).accessToken;
}

// Reruns reuse the squad by name, so the load-test user keeps a single squad.
function findOrCreateSquad(token) {
  const { squads } = body(api('GET', `/squads?limit=${PAGE_LIMIT}`, '/api/v1/squads', { token }));
  const existing = squads.find((s) => s.name === SQUAD_NAME);
  if (existing) {
    return existing.id;
  }

  return body(api('POST', '/squads', '/api/v1/squads', {
    token,
    payload: { name: SQUAD_NAME },
    expected: STATUS.CREATED,
  })).id;
}

// Returns the squad's open events, creating some first if there are too few.
function ensureEvents(token, squadID) {
  const { events } = body(api('GET', `/squads/${squadID}/events?limit=${PAGE_LIMIT}`,
    '/api/v1/squads/:squadID/events', { token }));
  const ids = events.filter((e) => e.status !== CLOSED_STATUS).map((e) => e.id);

  while (ids.length < SEED_EVENT_COUNT) {
    ids.push(body(createEvent(token, squadID, `Load test seed ${ids.length + 1}`)).id);
  }

  return ids;
}

function createEvent(token, squadID, name) {
  const startsAt = Date.now() + EVENT_STARTS_IN_DAYS * MS_PER_DAY;

  return api('POST', `/squads/${squadID}/events`, '/api/v1/squads/:squadID/events', {
    token,
    payload: {
      name,
      type: randomItem(EVENT_TYPES),
      startsAt: new Date(startsAt).toISOString(),
      votingDeadline: new Date(startsAt - VOTING_CLOSES_DAYS_BEFORE * MS_PER_DAY).toISOString(),
    },
    expected: STATUS.CREATED,
  });
}

// api sends one request, tagged with its route pattern so the k6 summary and
// metrics group by route, and checks it got the expected status. Passing that
// status to responseCallback keeps deliberate errors out of http_req_failed.
function api(method, path, name, { token, payload, expected = STATUS.OK } = {}) {
  const headers = { 'Content-Type': 'application/json' };
  if (token) {
    headers.Authorization = `Bearer ${token}`;
  }

  const res = http.request(method, `${API}${path}`, payload === undefined ? null : JSON.stringify(payload), {
    headers,
    tags: { name },
    responseCallback: http.expectedStatuses(expected),
  });
  check(res, { [`${method} ${name} is ${expected}`]: (r) => r.status === expected });

  return res;
}

// body returns the data of a response envelope, failing setup on a bad one.
function body(res) {
  const parsed = res.json();
  if (!parsed || !parsed.success) {
    fail(`${res.request.method} ${res.url} failed with ${res.status}: ${res.body}`);
  }

  return parsed.data;
}

function pickAction() {
  let roll = Math.random() * TOTAL_WEIGHT;
  for (const action of ACTIONS) {
    roll -= action.weight;
    if (roll < 0) {
      return action;
    }
  }

  return ACTIONS[ACTIONS.length - 1];
}

function randomItem(items) {
  return items[Math.floor(Math.random() * items.length)];
}

// durationMs parses k6-style durations such as "30s", "5m" or "1h30m".
function durationMs(duration) {
  const parts = [...duration.matchAll(/(\d+(?:\.\d+)?)(ms|s|m|h)/g)];
  if (parts.length === 0) {
    fail(`cannot parse duration "${duration}"`);
  }

  return parts.reduce((sum, [, value, unit]) => sum + Number(value) * DURATION_UNITS_MS[unit], 0);
}
