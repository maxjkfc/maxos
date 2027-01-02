# maxos

Go + PostgreSQL + MCP server, exposed through a Cloudflare Tunnel and protected by Cloudflare Access.

MCP tools: `capture` and `inbox_recent` for raw notes, and for bookkeeping `bookkeeping_context`, `record_expense`, `record_income`, `record_transfer`, `record_exchange`, `record_dealing`, `record_reward`, `list_drafts`, `confirm_drafts`, `discard_draft`, `find_transactions`, `void_transaction`, `reconcile_account`, `get_balances`, `get_dealings`, `get_budgets`, `set_area_budget`, `set_project_budget`, `set_active_project`, `record_trade`, `record_share_change`, `add_instrument`, `get_net_worth`, `get_investments`, `get_monthly_review`, `compare_statement`, `set_posting_dates`, `set_recurring_charge`, `stop_recurring_charge`, `get_recurring_charges`, `settle_recurring_charges`, `set_average_cost`, `set_net_worth_goal`, `get_cash_flow`, `set_target_mix`, `add_account` and `change_account`. Transactions are always recorded as drafts until the owner confirms them; budgets, the active days of a project, posting dates, recurring charges, average costs, an added instrument, an added account and a change of an account take effect at once. Design: [docs/design/m3-mcp-tools.md](docs/design/m3-mcp-tools.md).

An expense, an income, a reward or a fee in another currency that comes without its amount in TWD gets it from the central bank's rate of the day, or of the last day before it that has one, read from `api.frankfurter.dev`; the request carries only a currency and a date. What is paid or received in crypto gets its price of the day instead, from the source below. The rules for days without a rate and days to come are in the design.

The net worth page (`/app/networth`) values what is held at the prices of the day: the same rates for currencies, and the public daily closes of Binance (`data-api.binance.vision`) for crypto, and those of Yahoo Finance (`query1.finance.yahoo.com`) for stocks and funds. The requests carry only a code and days. Design: [docs/design/m4-net-worth.md](docs/design/m4-net-worth.md).

`MAXOS_DB_NAME` in `.env` says which database the compose service uses, and has no default, so that the tools never write to the real ledger by oversight. To try them, run `make trial-db` (a copy called `maxos_trial`) and set it to `maxos_trial`; the web pages then show the trial data too. `maxos` is the real ledger.

## Run

You need Go, Docker (PostgreSQL, sqlc and the service run in it) and golangci-lint v2.

```sh
cp .env.example .env     # set POSTGRES_PASSWORD (and the Access values for `serve`); MAXOS_DB_NAME=maxos for the real ledger
make up                  # start PostgreSQL (127.0.0.1:55432)
make migrate             # apply migrations to the database maxos
make view                # show the pages at http://127.0.0.1:8090/app/, on this machine only; shows the database MAXOS_DB_NAME in .env names
make view-tailnet        # the same pages for your own Tailscale account, through `tailscale serve` (see Web pages below)
make record-tailnet      # view-tailnet, and you can note expenses, incomes and transfers from the phone (see Web pages below)
make record-up           # record-tailnet in a container that stays up; record-down removes it, record-migrate migrates its database
make check               # go vet + golangci-lint + go test against a real Postgres (maxos_test) + sqlc drift check
make sqlc                # regenerate app/*/adapter/out/persistence/postgres/dbgen (Docker)
make backup              # write the real ledger to ~/maxos-backups and check that the file restores
make backup-check FILE=… # check a backup again
make restore FILE=… DB=… # restore a backup into a new database
```

Commands (`maxos <command>`), configured through environment variables:

| Command     | Purpose                                                             | Required env                                                              |
|-------------|---------------------------------------------------------------------|---------------------------------------------------------------------------|
| `migrate`   | Apply migrations                                                    | `MAXOS_DATABASE_URL`                                                      |
| `serve`     | HTTP MCP endpoint at `/mcp` and the read-only pages under `/app/`, every request verified by Access JWT | `MAXOS_DATABASE_URL`, `MAXOS_ACCESS_TEAM_DOMAIN`, `MAXOS_ACCESS_AUD`      |
| `view`      | The read-only pages on this machine only (`127.0.0.1`, `--port`, default 8090), with no sign-in and a database connection that refuses writes | `MAXOS_DATABASE_URL` |
| `view tailnet` | The same pages for your own Tailscale account, through `tailscale serve` on this machine (listens on `127.0.0.1`, `--port`, default 8091; in a container with `--container`, see below); with `--record` also a page that notes expenses as drafts | `MAXOS_DATABASE_URL`, `MAXOS_TAILSCALE_HOST`, `MAXOS_TAILSCALE_LOGIN` |
| `mcp-stdio` | MCP over stdio for local clients (actor `local`, source `mcp-stdio`); `view tailnet --record --mcp` serves the same tools over HTTP to your Tailscale account | `MAXOS_DATABASE_URL`                                                      |
| `import moze plan\|apply\|confirm\|verify\|status\|void\|retire` | Bring a MOZE export into the ledger as drafts, confirm it month by month and compare it with the export (see [Import from MOZE](#import-from-moze) below) | `MAXOS_DATABASE_URL` (not for `plan`); `MAXOS_MOZE_DIR` is optional |

The database URL carries no password: it is read from `PGPASSWORD` (`make` sets it from `POSTGRES_PASSWORD`, compose sets it for the `maxos` service), so `/`, `@` and `%` are safe in the password. Single-quote the value in `.env` (`POSTGRES_PASSWORD='...'`): `.env` is read by both bash and compose, and unquoted `&`, `$`, spaces or `#` are interpreted differently by each. When running binaries by hand, use `MAXOS_DATABASE_URL=postgres://maxos@127.0.0.1:55432/maxos?sslmode=disable` and export `PGPASSWORD`.

`MAXOS_HTTP_ADDR` defaults to `:8080`. `make tunnel-up` additionally starts `cloudflared` and needs `TUNNEL_TOKEN`.

`MAXOS_TIMEZONE` is optional: an IANA zone name (default `Asia/Taipei`) for where you live. It decides what day it is, so a confirmed transaction dated in the future counts in balances only from its day, and each period of an instalment plan counts from the day it falls due. A budget is compared with what has been spent by that day in the same way: an expense counts toward it from its day on. A name that is not a zone stops the command at start.

## Data

The raw notes are in `inbox_item`; what transactions are described with (areas, parties, projects, tags) is in the `catalog_*` tables, and the ledger in the `fin_*` tables. Backing up and restoring: [docs/design/m6-review.md](docs/design/m6-review.md).

## Web pages

`maxos serve` also serves a read-only view of the ledger under `/app/`, in Traditional Chinese: the home page (總覽: the net worth and what was earned and spent this month, then what is worth a look today, one notice each, such as a card that is due, drafts that wait, whether more was spent than last month and on what, and which investment gains most), the accounts (帳戶: the balances added up per instrument and by kind of account, never across instruments, next to dealings and the credit cards' due dates; while drafts wait to be confirmed it shows what the balances would be with them confirmed, labelled as a preview, and the actual balances once they are), a dashboard of any day, week, month, year or range of days (`/app/dashboard`: what came in and was spent, not the net worth or the list of transactions, which have pages of their own), transactions with their time, category and account, drafts waiting to be confirmed, credit card statements, budgets, a review of each month, and spending (of this month unless another day, week, month, year or range is chosen), with charts drawn on the server as inline SVG. There is no JavaScript, no CDN and no request to any other site; every response carries `Content-Security-Policy: default-src 'self'`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer` and `Cache-Control: no-store` (except the style sheet, which has nothing of the ledger in it and is cached by the version in its link), and only `GET` and `HEAD` are served (anything else is `405`). The page header shows the email of the signed-in user.

To look at the pages without Cloudflare, run `make view` and open http://127.0.0.1:8090/app/. It shows the database that `MAXOS_DB_NAME` names, which has to exist: `make migrate` makes the tables of `maxos`, `make trial-db` makes `maxos_trial`. It needs no sign-in, so whoever can run a program on this machine can read the ledger while it runs; it answers this machine only, has no `/mcp`, and cannot write. Never point a tunnel or a proxy at it.

The pages of `serve` need the same Cloudflare Access setup as `/mcp` (issue #2): they sit behind the same Access verifier, so a request without a valid `Cf-Access-Jwt-Assertion` header gets the same `401` as `/mcp`, the `CF_Authorization` cookie alone is not honoured, and `serve` has no switch that turns verification off, locally included. The verifier and the security headers are in front of the whole server, including what its router answers on its own: without a token even `/`, `//app`, `/app/../mcp` or `OPTIONS *` is a `401` and never a redirect, a `404` or a bare `200`, so the paths that exist are not told to anyone who is not signed in. `/mcp` carries the same headers, with `Cache-Control: no-store, no-transform`. The public hostname of the tunnel has to route `/app/*` to the app as well as `/mcp`, and the Access application has to cover both paths. The tests sign their own tokens with a self-signed key (`internal/webtest`); real Access is not reachable from them.

Design, routes and the one write action there is: [docs/design/web-readonly.md](docs/design/web-readonly.md).

### On a phone, through Tailscale

`maxos view tailnet` (`make view-tailnet`) shows the pages of `view` to your own Tailscale account and to no other account of the tailnet. It listens on `127.0.0.1` only, has no `/mcp` and cannot write (`--record` and `--mcp`, below, change the last two). `tailscale serve`, run on the same machine, forwards HTTPS from the tailnet to it and says who is asking. A request is answered only when its `Host` is this machine's name in the tailnet and it carries exactly one `Tailscale-User-Login`, equal to your account; another account, a tagged device and Funnel get `403`.

Set both in `.env`; the command does not start without them:

```sh
MAXOS_TAILSCALE_HOST=mac-mini.example-tailnet.ts.net  # tailscale status --json | jq -r .Self.DNSName
MAXOS_TAILSCALE_LOGIN=you@example.com                 # tailscale status --json | jq -r '.User[.Self.UserID|tostring].LoginName'
```

Turn it on. `tailscale serve` needs HTTPS certificates enabled for the tailnet, and a certificate puts the name of the machine in the public Certificate Transparency log.

```sh
tailscale serve status     # 443 has to be free: `tailscale serve` below would replace what it serves
make view-tailnet          # stays in the foreground
tailscale serve --bg 8091  # in another terminal, on the same machine
```

Then open `https://mac-mini.example-tailnet.ts.net/app/` on the phone (your own name of the machine). When 443 already serves something, take another port: `tailscale serve --bg --https=8443 8091`, `https://…:8443/app/` on the phone, and `--https=8443` in the command that turns it off.

Turn it off, both parts: the forwarding outlives the program and a reboot, and would pass on to whatever listens on the port next. `off` removes every path served on 443.

```sh
tailscale serve --https=443 off
# and Ctrl-C in the terminal of make view-tailnet
```

#### Noting transactions from the phone

`maxos view tailnet --record` (`make record-tailnet`, in place of `make view-tailnet`) adds one page that writes, 記帳 (`/app/expenses/new`): an expense, an income or a transfer between two accounts (`?kind=expense|income|transfer`: an amount, a category or the account it goes to, an account, a day and a description) is noted as a draft, the way the tools of the AI note one, and the page says how many noted drafts wait; a second button notes it and confirms it at once. `/app/expenses/drafts` lists the drafts, with a button to confirm and one to discard each, and one that confirms all that are listed: a draft confirmed or discarded there comes back to that page, at the draft after it. Nothing counts until it is confirmed. Everything else is as `view tailnet`: the same guard, no `/mcp`, `127.0.0.1` only. What differs is that the connection to the database can write.

With `--record` the limits below are no longer about reading only: every device of your Tailscale account, and any program on this machine that connects to the port, can note, confirm and discard drafts too, and answer the recurring charges that are due (`/app/recurring`): record one as confirmed, skip a day, or stop one.

A form is taken only from a page of the site itself (the browser has to say `Sec-Fetch-Site: same-origin`: Safari and every browser of iOS from 16.4, Chrome from 76, Firefox from 90; an older one gets a `403` that says so) and with the token the page was given, which is good for twelve hours and for one run of the program: after a restart, load the page again. `view`, `view tailnet` without the flag and `serve` have no such page and answer a form with `405`.

A form that does not read (an amount, a day, a transfer to the account it is from) comes back filled as it was, with the key it was sent with, and says what to put right; what was filled is in the address of that page. What it does not do: exchanges, trades and the other kinds, an expense or income in several lines or paid by someone else, a fee of a transfer, voiding what is confirmed. Those are for the AI.

A draft is changed with 修改 beside it, when the form can say all of it (an expense or income of one category from one account, a transfer of a currency between two, with a description of one line and no merchant, tags, memo, discount or share): the form opens filled with it, and sent it notes what it says as a new draft and then discards the old one. Its kind cannot be changed; its project goes with it, and so does the area of an income or a transfer, and the form says which they are; the area of an expense is a field of the form: they do not follow a day that is changed into or out of the days of a project; what it is worth in TWD is worked out anew at the rate of its day, so an amount in TWD that the AI was given for it is lost. A draft that a recurring charge was settled with is no longer tied to the charge once it is changed, as when it is discarded. A draft that has more than the form can say is changed by the AI, or discarded and noted again.

Limits:

- Every device of your Tailscale account can read the pages, ones added later included. A server added with an auth key of yours, without a tag, is one.
- A program on this machine can connect to the port and write the headers itself, just as it can read the pages of `view`.
- Only the web server of `tailscale serve` removes headers that a sender wrote. Never point `tailscale funnel`, `tailscale serve --tcp` or `--tls-terminated-tcp`, another proxy or a tunnel at the port.
- It needs Tailscale with a network interface of its own, as the macOS app has: `tailscale status --json | jq .TUN` must say `true`. `tailscaled --tun=userspace-networking` forwards connections from the tailnet to `127.0.0.1` itself, past `serve`, with whatever headers the sender writes.
- Serve nothing else under the same name and port (`--set-path`): a script of another service there is of the same origin as the pages, and could read them in your browser.

#### The tools through Tailscale

`maxos view tailnet --record --mcp` also serves the MCP tools at `/mcp`, to the same Tailscale account, behind the same guard as the pages. It is all of the tools: they confirm, void, change accounts and set budgets, which the pages cannot. The `record` service of `compose.yaml` runs with it. A client connects to `https://<name of the machine in the tailnet>/mcp`, from this machine or any other device of the account, and has nothing to keep: no key, and no process of its own.

```sh
claude mcp add --transport http maxos https://mac-mini.example-tailnet.ts.net/mcp
```

Every request stands alone, so the service can be updated and started again without the clients connecting anew. A call made while it starts again fails, and can be made again with the same `idempotency_key`; a client that keeps the list of tools may have to connect anew to see a tool that an update added or changed. `maxos mcp-stdio` stays, for a client that can only start a process, as the Claude desktop app.

What it adds to the limits above:

- Every device of your Tailscale account, and every program on them that can send a request, has all of the tools. A phone that is lost while signed in to Tailscale is one.
- Tailscale says who a request is from by the device, not by anything the sender holds. A page of any web site, open in a browser on one of your devices, could therefore send requests that count as yours, so the tools refuse what a browser sends: a request with an `Origin`, `Sec-Fetch-Site` or `Sec-Fetch-Dest` header gets a `403`, and only a `POST` of `application/json` is taken, which a page of another site cannot send without asking first. A client of the tools sends none of those headers (`Sec-Fetch-Mode` alone is let through: the `fetch` of Node sends it). What is not a web page still counts as you: a browser extension that removes headers, an app, any program on the device.
- What a tool notes is recorded as from `mcp-tailnet`, by the login of the account.

#### In a container, so that it stays up

`make record-up` runs `view tailnet --record --mcp` as the `record` service of `compose.yaml` instead of in a terminal: Docker starts it again after a crash and when Docker itself starts (have it start when you log in). It needs `MAXOS_TAILSCALE_HOST` and `MAXOS_TAILSCALE_LOGIN` in `.env`, waits until the pages listen, and fails when they do not (`docker compose logs record` says why). Run it again after an update: it builds the new version. When the update has a migration, run `make record-migrate` first, which migrates the database that `MAXOS_DB_NAME` names (`make migrate` is of `maxos` whatever that says). `make record-down` stops and removes it, and so does `make down`. Stop it before restoring a backup. `tailscale serve --bg 8091` is the same, on the machine itself, and so is turning that off.

What differs from running it on the machine, and has to stay as `compose.yaml` has it:

- The port is published to `127.0.0.1` of the machine only. In a container the pages cannot tell `tailscale serve` from anything else that reaches them (`--container`: they listen on every address of the container, and take requests from the private addresses of its network), so a port published to every interface (`"8091:8091"`) would let anyone on the local network write the headers, and use all of the tools.
- The service is on a network of its own with the database. A container put on that network could do the same, and so can any container that reaches the loopback of the machine (`host.docker.internal`): like a program on the machine, it is trusted.
- On Linux it needs Docker Engine 28 or later: before that, a machine on the same network segment could reach a port published to `127.0.0.1`.
- `--container` refuses to start outside a container, where it would listen on every interface of the machine.
- The first `make` target that starts the database after this was added (`record-up`, but `up`, `view`, `backup` and `check` too) starts it again, to put it on that network: connections to it are cut for a moment.

#### Asking a model about the spending

With a key of the Claude API in `.env`, the pages of `view tailnet --record` get one more, 分析 (`/app/analyses`): pick one of the last twelve months, add a question if you have one, and a model says how the month's spending went. Without a key the page is not there.

```sh
MAXOS_ANTHROPIC_API_KEY=sk-ant-...        # https://platform.claude.com/settings/keys
# MAXOS_ANTHROPIC_MODEL=claude-sonnet-5-6  # the default
```

Then `make record-migrate` once (migration 0019) and `make record-up`.

- **What leaves the machine**, to Anthropic, each time you ask: the totals of the month and of the days it is compared with (income, rewards, spending, what was left), the spending by category beside the month before and the same month a year before, the spending of each of the last twelve months, the spending of each day of the month, the 40 largest expenses of the month (day, category, amount, merchant and description) and your question. Not the names or balances of accounts, nor the net worth or the investments; but what you wrote in the description of an expense is sent as it is. Of a transfer or another kind that has a fee, only its kind is sent, not its description, which often names accounts. The page says so under the button.
- **What it costs**: each answer is paid from the credit of the key's organization; the page of an answer shows the tokens it took, which include what the model thought before it answered (at most 16,000 of output for one answer). A day has at most 10, and one at a time. Give the key a workspace of its own with a spend limit: when it is reached, the page says that the credit or the limit is used up.
- **What the answer is**: words of a model, which can be wrong. It is stored (`fin_analysis`) and shown, and nothing else reads it; the page links to the dashboard and the spending of the same month, which are what counts. The model is given no tools: it cannot read anything else or write anything.
- The page waits for the answer by loading itself again every few seconds. An answer that has not come after eight minutes, as when the container was restarted meanwhile, is shown as failed: ask again.

#### Noting expenses from a picture

With the same key, the pages get 圖片記帳 (`/app/scans/new`): give it a photograph of a receipt, a screenshot of a payment or of a list of transactions, and a model reads the expenses off it. Each becomes a **draft**, which you confirm or discard on the page that notes transactions, as any draft; nothing counts before that. A draft has the area that most of the last ten expenses of its category had, which is a guess: change it on the draft when it is wrong. `make record-migrate` once more for it (migration 0020).

- **What leaves the machine**: the picture, today's date, the names and kinds of your accounts, the names of your expense categories and the codes of your currencies, which the model chooses among. Not balances, and no transaction that is there already. The picture is written anew before it is sent, so what a camera adds to a photograph (where and when it was taken, and with what) does not go with it.
- **The picture is kept while a draft waits**: 看原圖 on the draft shows what was sent, and it is deleted as the last draft that was read off it is confirmed or discarded. One that no draft came of is not kept. `make backup` and `make trial-db` leave the pictures out. It takes `make record-migrate` once more (migration 0024), before `make record-up`.
- **What it costs**: AI 花費 (`/app/costs`) keeps every call of the Claude API, for pictures, invoices and analyses, with its tokens and what they cost in USD by the list price of the day (`app/finance/adapter/out/claude/price.go`). The bill of Anthropic is what counts: taxes, discounts and calls that were cut off are not in it.
- **What is noted**: only expenses, and only those that can be told whole: a day, an amount, a currency, and an account and a category that are named exactly as yours are. The model is told not to guess the account: when the picture does not show what paid, the entry is listed as not noted, unless you chose an account to fall back on. Incomes, refunds and transfers are listed and not noted.
- **From the share sheet of an iPhone**: a picture can be sent without opening the page. A shortcut in the share sheet posts the screenshot to `/app/scans/shortcut` and shows what was noted as a notification; the page 圖片記帳 lists the steps to make it. The phone has to be on the tailnet. There is no key to keep in the shortcut: the request is told from a page's by the header `X-Maxos-Sender`.
- **Twice**: a transaction of the same day, account and amount that is there already is not noted again, so a list that overlaps what you noted before, or the same picture given twice, adds nothing.
- **It can misread**: check the amount, the day and the account before you confirm. A day has at most 30 pictures, one at a time, and a picture at most 40 entries. A JPEG or PNG of up to 12 MiB is taken, and made smaller before it is sent. A screenshot of a very long list is refused, because it would be too small to read: give it in parts. HEIC is not read: take a screenshot, or let the phone convert it.

#### Rewards and fees that come with an expense

規則 (`/app/rules`, with `--record`) keeps a rule for an account: what it gives back of what it spends in a month, in up to three tiers (for example 3 % of the first 2,000 USD and 1 % of the rest), and the fee of a purchase abroad, in percent. The fee can be switched off and on there without losing what it was set to; while it is off none is recorded. `make record-migrate` once more for it (migrations 0022 and 0023), before `make record-up`.

An expense that is noted on an account with a rule, from the form, by the AI, from a picture or from an invoice, has its reward noted with it as a draft of its own; one that you tick as 國外交易 (the AI and the reader of pictures say so themselves) has the fee noted too. They are confirmed and discarded with the expense, and noted anew when the expense is changed. The fee is a guess until the statement says what it was: discard it or change it then.

Only a calendar month and one currency are counted: an expense in another currency than the rule's is given nothing. A card whose reward depends on what was bought, or where, cannot be told here.

#### Fetching invoices

With a key of [發票存摺](https://invos.com.tw) as well, the pages get 發票 (`/app/invoices`): the e-invoices of your carrier (載具) are fetched every few hours, and when you press the button, and each new one becomes a **draft** of an expense, which you confirm or discard on the page that notes transactions. `make record-migrate` once more for it (migration 0021), before `make record-up`: with the key and without the migration the app does not start, and says so.

```sh
MAXOS_INVOS_KEY=inv_...            # 發票存摺 App: 個人設定 › 隱私與通知 › 我的金鑰
MAXOS_INVOS_ACCOUNT=...            # the name of the account a draft charges at a seller that is new
MAXOS_INVOS_SINCE=2026-11-01       # only invoices of this day or later are noted
```

- **Where they come from**: the MCP server of 發票存摺 (`mdata-mcp.invos.com.tw`), which is a service of a company, not of the Ministry of Finance: its API is not given to a person. The key only reads, and **runs out after at most 180 days**: the overview then says so, and you make another in the app. Only invoices of carriers that are joined (歸戶) to your mobile barcode are there.
- **What leaves the machine**: of each new invoice that is to be noted, the seller, what was bought, the amount and the currency, with the names of your expense categories, go to the Claude API, which tells the category. Not the number, when it was issued, or any account or transaction; and nothing of an invoice that is not noted because an expense like it is there already. It needs `MAXOS_ANTHROPIC_API_KEY`: a key of the invoices without one is refused at the start.
- **The account is a guess**: an invoice does not say what paid it. A draft charges the account that paid most of your last five confirmed expenses at the same seller, of the year before the invoice and in its currency, and `MAXOS_INVOS_ACCOUNT` when there are none. An expense is known as at the seller by an invoice of the same company that was noted as it or that it was there for already, and where there is none, by its merchant; one that you noted yourself without a merchant and that no invoice came for is not. Change the account of a draft on the page before you confirm it when another paid: the next guesses at that seller count it.
- **The area is a guess** as well, as on a draft from a picture: that of most of your last ten confirmed expenses of the category that have one, of a year and of no project, so that the draft counts in a budget once it is confirmed. On a day of a project that has an area of its own it is that one, and with no such expense it is none.
- **Twice**: an invoice whose day and amount an expense that is there already has, in any account, is not noted. One that you noted with another day or amount (a discount, two receipts as one) is not told as the same, and becomes a draft. A draft that an expense is like, of at most three days before or after it with the same amount, or paid in another currency and worth about as much (within 5%), says 可能已經記過 with that expense, also when you record the expense later: discard the draft when they are one.
- **From abroad**: an invoice in another currency is noted in that currency, at the rate of its day.
- **Waiting**: an invoice whose category the model did not tell, or whose rate was not to be had, waits and is tried again by the next fetches, for two weeks at the most; the page lists it as not noted yet. An invoice the source gives and that cannot be read is left out, and the page says how many there were.
- An invoice is dealt with once: discarding its draft does not bring it back. The owner may fetch 24 times a day, and the clock 12.

## Import from MOZE

- `maxos import moze` brings a MOZE CSV export into the ledger, always as drafts first. `plan` works out what the export comes to, adds the entries the mapping file (`mapping.yaml`) lacks to it, each marked `# guessed`, and writes a report, without touching the database. `apply` creates the reference data and records every row as a draft; running it again adds nothing twice. `confirm --month YYYY-MM` confirms one month in order (MOZE's balance adjustments included) and compares the month-end balances with the export. `verify` compares every confirmed month, and `status` shows how far each month has got.
- When the mapping or a row of the export changes after its month was confirmed, the commands name the confirmed transactions that are in the way. `void` lists them, and `void --yes` with how many they are voids them, and nothing else; `apply` then records them again as drafts. Back up the database first: a void cannot be undone.
- `apply` refuses while the mapping still has `# guessed` marks: look at each entry, correct it and remove the mark first (the instruments it creates cannot be changed afterwards, and an account that has imported transactions keeps its kind and institution, and, until the import is retired, its name too, and cannot be archived).
- `retire` is for when you stop using MOZE: with `--yes`, `apply`, `confirm` and `void` do nothing from then on, and the tools may confirm, discard and void what the import recorded (but its instalment plans and opening balances, which they cannot record again, are only confirmed), and rename or archive its accounts. It cannot be undone, so confirm every month you want imported first (MOZE's balance adjustments are reconciled by `confirm` only), and back up the database; while drafts of the import are left it wants `--with-drafts` too.
- The export must be the complete history: one that starts later than the import in the ledger does is refused, with the transactions before it listed; one that ends earlier is fine, and what the ledger has after its last day is left alone.
- The files (the newest `MOZE_*.csv`, `mapping.yaml` and `rates.csv`) live in `MAXOS_MOZE_DIR`, `~/.config/maxos/moze/` when it is not set. They are personal data and never go into the repository. Design and rules: [docs/design/m2-moze-import.md](docs/design/m2-moze-import.md).
