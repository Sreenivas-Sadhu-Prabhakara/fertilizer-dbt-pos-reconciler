# Fertilizer DBT PoS Reconciler

A free, single-binary tool for fertilizer retailers in India. Import your PoS sales, your receipts and your opening stock as CSV files, and it reconciles opening, received, sold and closing stock **per product and per batch**, sets your Fertiliser (Control) Order stock register beside the PoS stock, and flags negative or implausible stock before an inspector does.

Part of [Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/), free open-source tools for micro and small businesses in India and the Philippines. Explainer: <https://sreenivas-sadhu-prabhakara.github.io/fertilizer-dbt-pos-reconciler/>

It runs on your own machine, serves a small web interface from the binary, and keeps everything in one local JSON file. It makes no network call of any kind.

## What it does

Every bag sold under DBT goes through the PoS device; every bag also has to be in the stock register. The two drift apart: a receipt not acknowledged on the device, a sale written against the wrong batch, a PoS export imported twice, a bag missing from the floor. Given the files you already have, the tool:

- **Reconciles** opening + received − sold = closing for every product and every batch. A PoS sale with no batch is taken from the oldest batch in stock first; a sale that names a batch is taken from that batch.
- **Sets the register beside the PoS.** The register counts every receipt; the PoS counts only receipts acknowledged on the device. If you import the PoS's own stock figure, the gap is measured against it and broken into its parts: unacknowledged receipts, an opening difference, and whatever the files do not explain. The parts always add up to the gap.
- **Walks the period day by day**, receipts before sales on each day, and flags the first day a product went negative, a batch sold before it arrived, and a batch never received at all.
- **Flags the implausible**: a sale above a bags-per-sale limit you set, a sale that is not a whole number of bags, a duplicated PoS line, a receipt from a supplier or of a product not covered by a certificate of source on file, and a physical count that does not match, by product or by batch.
- **Writes out the stock register** as it should read: per product, per day, opening, received (with supplier and invoice), sold on the PoS, closing. Also the reconciliation and the exception list, each as CSV.

Exceptions are ranked **high** (negative stock, unknown batch, register–PoS gap, stock short on a count), **medium** (what causes or explains a high), and **low** (housekeeping).

A worked example ships in the tool (one invented month at an invented dealer). Load it with one button: it finds Urea 208 bags apart from the PoS because a 200-bag receipt was never acknowledged on the device and the PoS is 8 bags below its own transactions; DAP gone negative on 3 November; and MOP 2 bags short on the shelf with a sale of a batch the shop never received.

## Who it's for

Fertilizer retail dealers authorised under the Fertiliser (Control) Order who sell subsidised fertilizer through a PoS device: village input shops, co-operative sale points, PACS outlets, agri-input stores. Most keep the register by hand from the day's sale slips; this is for checking it before the month closes or before an inspection.

## The named rules it implements

| What the tool does | Instrument |
| --- | --- |
| Keeps the stock register's arithmetic (opening + received − sold = closing, never negative) for each product and batch, in a form an inspector can check | Fertiliser (Control) Order, 1985, made under the Essential Commodities Act, 1955 (register format and clause: check current rules and your state's notification) |
| Checks each receipt's supplier and product against the certificates of source (commonly called the O-Form) on file | Fertiliser (Control) Order, 1985: a dealer stocks only from sources covered by their authorisation (form name and content: check with your agriculture department) |
| Counts PoS sales as the record of what went out, and only device-acknowledged receipts into the PoS stock | Direct Benefit Transfer for fertilizer subsidy, Department of Fertilizers; PoS devices reporting to iFMS / mFMS |

No rate, threshold, form number or clause number is hard-coded. The bags-per-sale limit and the match tolerance are your own settings, off (0) by default.

## Install and run

One binary, nothing outside the Go standard library. With Go 1.25 or later:

```sh
go build -o fertilizer-dbt-pos-reconciler .
./fertilizer-dbt-pos-reconciler

# or straight from the source
go run .

# a different port or data file
./fertilizer-dbt-pos-reconciler -addr 127.0.0.1:8137 -data ~/fertilizer-stock.json
```

Then open <http://127.0.0.1:8080/>.

| Flag | Default | Meaning |
| --- | --- | --- |
| `-addr` | `127.0.0.1:8080` | Address to listen on. Loopback only, so nothing on your network can reach it. |
| `-data` | `./fertilizer-dbt-pos-reconciler-data.json` | The local data file. |

Tests: `go test ./...` (also `gofmt -l .` and `go vet ./...`).

### Files it reads

| File | Columns (header names matched loosely) |
| --- | --- |
| PoS sales | date, transaction id, product, batch (optional), quantity, unit |
| Receipts | date, supplier, invoice/challan no, product, batch, quantity, unit, pos ack (yes / no / date) |
| Opening stock | product, batch, quantity, unit |
| PoS stock report | product, opening, closing, unit |
| Physical count | product, batch (optional), quantity, unit |

Quantities in bags (the default), kg or MT; MT is read as an exact decimal, never a float, and must land on a whole kilogram. Dates in YYYY-MM-DD or DD-MM-YYYY (also DD/MM/YYYY, DD-Mon-YYYY). A product is matched by its code, name or any alias you list. A bad row is skipped with a warning naming its line; the rest are kept. Each import replaces or adds to the rows of its kind.

### Where your data is stored

One JSON file named by `-data`, shown in the interface, written owner-only and atomically (temporary file, then rename). Back it up by copying it. Nothing leaves the machine: no account, no telemetry, no update check, no connection to the PoS, iFMS or any government system.

## Scope and accuracy

This is a reconciliation aid. It is not legal advice, it files nothing, and it knows only what is in the files you import.

- **It does not do**: sales returns, transfers between your own outlets, damaged-stock write-offs (record them as you would in your register; they will show as differences), prices, MRP or subsidy amounts, or anything about individual farmers. It does not store farmer details; strip them from a PoS export if it carries them.
- **Batches**: PoS exports often carry no batch. Such sales are allocated oldest batch first (opening stock, then receipts by date). That is this tool's convention, not a rule; your register may allocate differently.
- **The PoS side** is worked out as PoS opening + acknowledged receipts − PoS sales. If you do not import the PoS opening, the register opening is assumed and a low exception says so.
- **Bag weights** in the starting product list are the usual packing (urea 45 kg, the others 50 kg). The weight printed on your bag is the one that counts; edit the list.
- **Bags-per-sale limit**: off by default. Some states cap bags per farmer per transaction; the figure varies and changes, so check current rules before you set one.
- **Choices made for this build**: quantities are held as whole kilograms; same-day receipts are booked before same-day sales; a duplicate is the same date, transaction id, product, batch and quantity appearing more than once; physical counts given by batch are compared by batch, otherwise by product.

Confirm the register format, the certificate-of-source form and any per-sale limit with your district or state agriculture department.

MIT licensed.
