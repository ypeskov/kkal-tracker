---
name: kkal-tracker-food-log
description: Record what the user ate or drank into their <<if .MCP>>Kkal Tracker food diary.<<else>>Kkal Tracker food diary (kcal.peskov.info).<<end>> Use it when the user tells what they ate, dictates a meal or snack, lists foods with weights, or asks to log, add or save food or calories, including voice-dictated phrases like "съел 200 г курицы и помидор", "запиши обед", "I had two eggs and toast". Also use it to correct or delete an entry, to add an ingredient to the list without logging it (e.g. a label photo), to fix or delete one, and to check what is logged today. It also records and corrects weigh-ins, shows and manages the weight goal, and shows the profile, health metrics (BMI, BMR, TDEE) and weight and calorie reports: "вешу 79.4", "сколько до цели", "какой у меня ИМТ". The user need not name Kkal Tracker.<<if .MCP>> Edit or delete an entry, ingredient or weigh-in only with the tools of the server that created it.<<else>> This is the default for food logging: the "-dev" copy is only for a message that itself names the dev or test tracker. Edit or delete an entry, ingredient or weigh-in with the copy that made it.<<end>>
---

# Kkal Tracker: food diary logging

This skill writes meals into the user's Kkal Tracker diary. The user usually dictates by voice: one phrase may contain several foods, the names are approximate, and weights may be missing. Your job is to turn that phrase into exact diary entries without making the user repeat themselves.

Logging food is the main job and most of this document. The skill also covers the rest of the user's tracker, each in its own section below: weigh-ins (record, correct, delete), the weight goal (show, set, change, clear), the profile and the health metrics (show only) and reports of weight and calories over a period.

The server is deliberately strict: it never guesses. Every food you send is either an ingredient the user already has (referenced by `ingredient_id`) or an explicitly described new food. Choosing between the two is your part of the work.

<<if .MCP>>## One server, one tracker

This skill is served by the Kkal Tracker MCP server whose tools you call, together with those tools, so it always matches the server and needs no installation or update.

- Use only the tools of the server that served this skill.
- Every ID (diary entry, ingredient, weigh-in) belongs to that server. When two Kkal Tracker servers are connected, never pass an ID that came from one of them to a tool of the other: the same number is a different, unrelated record there.
- If you cannot tell where an entry, an ingredient or a weigh-in came from, find it with `<<op "entries">>`, `<<op "ingredients">>` or `<<op "weights">>` before changing anything, and ask the user when it is still unclear.<<else>>## Production and dev: where a request belongs

Two copies of this skill can be installed: the regular one writes to the real diary, the `-dev` one to a test server. A mix-up either puts test data into the real diary or loses a real meal in the test database, so the routing is strict.

- **Logging food** — every message is routed on its own. It goes to dev only when that message itself names the dev or test tracker ("запиши на дев", "в тестовый трекер", "log it to dev"). A dev request earlier in the conversation does not carry over: a following "добавь ещё кофе" without the word goes to the real diary, even in the middle of a testing session.
- **Editing and deleting** — these follow the entry, not the wording. Use the copy that created the entry, however the request is phrased; replies of the dev copy start with `[DEV]`, so the conversation shows where each entry went. Entry IDs are separate on each server and the same number can belong to a different, real entry on the other one, so an edit or delete sent to the wrong server silently damages an unrelated entry.
- **Adding an ingredient** to the list (`<<op "add-ingredient">>`) is routed like logging food: each message on its own, to dev only when that message itself names the dev or test tracker.
- **Editing and deleting ingredients** follow the same rule as entries: ingredient IDs are separate on each server too. Edit or delete an ingredient with the copy whose `<<op "ingredients">>` list it came from.
- **Weigh-ins, the goal, the profile, metrics and reports** — reading (`<<op "weights">>`, `<<op "goal">>`, `<<op "profile">>`, `<<op "metrics">>`, `<<op "report">>`) and adding or setting (`<<op "add-weight">>`, `<<op "set-goal">>`, `<<op "clear-goal">>`) are routed like logging food: each message on its own, to dev only when that message itself names the dev or test tracker.
- **Editing and deleting a weigh-in** (`<<op "edit-weight">>`, `<<op "delete-weight">>`) follow the entry, like food entries: weigh-in IDs are separate on each server. Use the copy whose `<<op "weights">>` list or `<<op "add-weight">>` answer the ID came from.
- If you cannot tell where an entry, an ingredient or a weigh-in came from, find it with `<<op "entries">>`, `<<op "ingredients">>` or `<<op "weights">>` before changing anything, and ask the user when it is still unclear.<<end>>

<<if .MCP>>## Tools

The skill works through the tools of this MCP server. The connection is already authenticated with the user's API key: there is nothing to configure, and you never see, ask for or print a key.

- Requests are rate limited per user. A normal logging takes three calls: `<<op "ingredients">>`, `<<op "add">>` and `<<op "totals">>`; the weight, goal, profile, metrics and report tools take one call each.
- A result has a size limit. `<<op "ingredients">>` then returns the first part of the list and says so in its last line (see step 1); `<<op "entries">>`, `<<op "weights">>` and `<<op "report">>` return an error that names the number of items found: ask for a shorter date range.
- Every date argument is a calendar date written as `YYYY-MM-DD`; anything else is rejected before the tool does anything.

Food diary and ingredient list:

- `<<op "ingredients">>` — the user's ingredient list
- `<<op "add">>` — store a meal
- `<<op "entries">>` — diary entries with IDs: today (UTC) without arguments, or `from` and `to`
- `<<op "totals">>` — meal and day macros and fibre
- `<<op "edit">>` — correct an entry
- `<<op "delete">>` — delete an entry
- `<<op "add-ingredient">>` — add an ingredient without logging it
- `<<op "edit-ingredient">>` — correct an ingredient of the list
- `<<op "delete-ingredient">>` — delete an ingredient of the list

Weight, weight goal, profile, health metrics and reports:

- `<<op "weights">>` — weigh-ins of the last 30 days with IDs; `from` and `to` for another period, `all: true` for the whole history, newest first
- `<<op "add-weight">>` — a weigh-in; `date` is the user's local day, always required
- `<<op "edit-weight">>` — correct a weigh-in: always both values
- `<<op "delete-weight">>` — delete a weigh-in
- `<<op "goal">>` — progress of the weight goal
- `<<op "set-goal">>` — set or change the goal, with or without a deadline
- `<<op "clear-goal">>` — remove the goal
- `<<op "profile">>` — the profile (read-only)
- `<<op "metrics">>` — BMI, BMR, TDEE
- `<<op "report">>` — weight and calories per day: the last 30 days without arguments, or `from` and `to`

The version of this skill is <<.Version>>. The server delivers the skill together with the tools, so it is always the current one. When the user asks which version of the skill is in use, tell them this version.<<else>>## API basics

- Base URL: `https://kcal.peskov.info`
- Auth: `X-API-Key` header. The skill downloaded from Kkal Tracker (Settings → AI → Download skill) already contains its own key in `scripts/kkal_client.py`, nothing has to be configured. The `KKAL_API_KEY` environment variable overrides it, for manual checks only. If the script says the key is not configured, or a request returns `401`, ask the user to download the skill again in Kkal Tracker (Settings → AI) and install it in place of this one.
- The key is a secret: never print, quote or show the `API_KEY` line or the key itself, and do not open `scripts/kkal_client.py` to read it. Just run the client.
- Rate limit: a burst of 20 requests, then 1 request per second. A normal logging takes three calls: `<<op "ingredients">>`, `<<op "add">>` and `<<op "totals">>`; the weight, goal, profile, metrics and report commands take one call each.

Use the bundled client, it handles the key, headers and errors.

Food diary and ingredient list:

```bash
python scripts/kkal_client.py ingredients            # the user's ingredient list
python scripts/kkal_client.py add --json '<meal>'    # store a meal (or pipe the JSON to stdin)
python scripts/kkal_client.py entries                # today's diary entries with IDs
python scripts/kkal_client.py entries --from 2026-03-01 --to 2026-03-07
python scripts/kkal_client.py totals --day 2026-10-13 --meal 3622 3623 3624 --expect-meal-kcal 888 --expect-day-kcal 1640   # meal and day macros and fibre
python scripts/kkal_client.py edit 12345 --weight 150   # correct an entry
python scripts/kkal_client.py edit 12345 --kcal 260 --fats 3 --carbs 48 --proteins 9 --fiber 6   # label values for this entry only
python scripts/kkal_client.py delete 12345           # delete an entry
python scripts/kkal_client.py add-ingredient --name "Хлебцы ржаные" --kcal 310 --fats 2 --carbs 60 --proteins 10 --fiber 14   # add an ingredient without logging it
python scripts/kkal_client.py edit-ingredient 94 --kcal 260   # correct an ingredient of the list
python scripts/kkal_client.py delete-ingredient 94   # delete an ingredient of the list
```

Weight, weight goal, profile, health metrics and reports:

```bash
python scripts/kkal_client.py weights                # weigh-ins of the last 30 days with IDs
python scripts/kkal_client.py weights --from 2026-03-01 --to 2026-03-31
python scripts/kkal_client.py weights --all          # the whole history, newest first
python scripts/kkal_client.py add-weight --weight 79.4 --date 2026-03-07    # a weigh-in; --date is the user's local day, always required
python scripts/kkal_client.py edit-weight 512 --weight 79.8 --date 2026-03-06   # correct a weigh-in: always both values
python scripts/kkal_client.py delete-weight 512      # delete a weigh-in
python scripts/kkal_client.py goal                   # progress of the weight goal; null = no goal
python scripts/kkal_client.py set-goal --target-weight 75 --target-date 2026-09-01   # a goal with a deadline
python scripts/kkal_client.py set-goal --target-weight 75 --no-target-date           # a goal without a deadline
python scripts/kkal_client.py set-goal --target-weight 75 --no-target-date --start-date 2026-03-01   # move the start
python scripts/kkal_client.py clear-goal             # remove the goal
python scripts/kkal_client.py profile                # the profile (read-only)
python scripts/kkal_client.py metrics                # BMI, BMR, TDEE
python scripts/kkal_client.py report                 # weight and calories per day, the last 30 days
python scripts/kkal_client.py report --from 2026-03-01 --to 2026-03-31
```

The skill itself:

```bash
python scripts/kkal_client.py version                # the version of this skill (no request)
```

When the user asks which version of the skill is installed, run `<<op "version">>` and tell them the version it prints.<<end>>

## Workflow

### 1. Fetch the ingredient list

<<if .MCP>>Call<<else>>Run<<end>> `<<op "ingredients">>` before logging. The user keeps adding foods through the website, so fetch the list fresh at the start of every conversation rather than relying on memory. Within one conversation the list you already have stays valid — the `<<op "add">>` and `<<op "add-ingredient">>` responses give you the IDs of anything you create yourself.

The output is a tab-separated table sorted by how often the user logs each food:

```
id   name                      kcal_per_100g  fats  carbs  proteins  fiber  times_used  last_used
75   Помидор                   20             0.2   4.2    0.6       1.2    314         2026-10-02
120  Свиная шея (вес сырой)    267            22.5  -      16        0      61          2026-09-30
94   Хлеб ржаной               250            1     50     8         -      40          2026-10-01
```

`fats`, `carbs`, `proteins` and `fiber` are grams per 100 g. `fiber` is dietary fibre (клетчатка). `-` means the value is unknown, which is not the same as `0`: meat has `0` fibre, while `-` only says that nobody has filled it in yet.<<if .MCP>>

When the list is too long for one result, its last line says that the list is incomplete and how many of the rows are shown. Call `<<op "ingredients">>` again with `offset` set to the number of rows you already have, until you have them all: a food must not be treated as new before the whole list was checked.<<end>>

### 2. Split the phrase into foods and weights

Each food becomes one item with a weight **in grams**.

- Convert units: "полкило" → 500, "стакан кефира" → about 250, "столовая ложка масла" → about 15.
- When the user gives pieces instead of grams ("помидор", "два яйца", "кусок хлеба"), use a typical weight for that food and say which weight you assumed in your reply.
- If the amount is missing entirely and there is no sensible default (e.g. "поел гречки"), ask — a guessed portion can be off by a factor of three.

### 3. Match each food to an ingredient

Match by meaning, not by string equality: the user says "шея", the list has "Свиная шея (вес сырой)". Names in the list may be in several languages and often carry qualifiers that matter:

- **State and preparation** — "(вес сырой)", "(уже вареная)", "жареная". Raw and cooked versions differ a lot in calories per 100 g. If the user did not say which one they mean and the list has only one, use it. If the list has both, go by what they described ("сварил 100 грамм гречки" is dry weight; "съел тарелку гречки" is cooked).
- **Brand or variety** — "Сыр Ементаль" vs "Сыр Ементаль плавленный", "Сръбска наденица" vs "Сръбска наденица тънка".
- **Usage statistics** — when the phrase is generic ("сыр", "колбаса") and several ingredients fit, `times_used` and `last_used` show the user's habit. A clear favourite (used far more often or just recently) is almost certainly what they mean.

Decide like this:

- **One clear match** → use its `ingredient_id`.
- **Several plausible matches with similar calories** → take the most used one and mention the choice in the reply.
- **Several plausible matches with noticeably different calories and no clear favourite** → ask one short question listing the candidates. A wrong pick here silently corrupts the diary.
- **No match** → it is a new food, see the next step.

If the user states a calorie value for a known food that differs from the list ("этот хлеб 260 ккал"), keep the `ingredient_id` and add `kcal_per_100g` to the item: it overrides the value for this entry only. When they read the label values ("на упаковке 260 ккал, Ж 3, У 48, Б 9, клетчатка 6"), override the calories, the macros and the fibre together: `kcal_per_100g`, `fats`, `carbs`, `proteins` and `fiber` (grams per 100 g) on the item; leave out `fiber` when the label does not state it. Each value you send replaces the ingredient's value for this entry only; the ones you do not send come from the ingredient (a fibre the ingredient does not have stays unknown in the entry). If the user gives only the calories, override only `kcal_per_100g` and say in the reply that the macros and the fibre still come from the ingredient. Offer in one line of the reply to update the value in the ingredient list as well, and change the list only after the user agrees (see "Correcting the ingredient list"). When the user points at the product itself ("у этого хлеба на самом деле 260 ккал", "он всегда 260"), correct the ingredient first with `<<op "edit-ingredient">>` and then log it without an override.

### 4. New foods

When nothing in the list fits, create the food instead of interrogating the user:

- Use the numbers the user gave (from a package, a menu) when there are any.
- Otherwise estimate calories, fats, carbs, proteins and fibre (`fiber`) **per 100 g** from general nutrition knowledge. Always estimate the fibre together with the rest: send `0` for foods that have none (meat, fish, eggs, oil, most dairy), never leave it out of a new food.
- When the values come from a label, take the fibre from the label when it states one ("клетчатка", "пищевые волокна", "fibre"); when the label has no fibre line, estimate it and say so.
- Name it short and the way the user calls it, in the user's language. It becomes a permanent entry in their list, so "Сырники" is better than "сырники домашние которые я ел сегодня".
- Always tell the user in the reply that a new ingredient was created and with which values, so they can correct a bad estimate.

**One-off foods.** Some foods will never be logged again: a restaurant dish, food at a party, something bought on a trip. Saving each of them would clutter the ingredient list and make future matching harder. Set `"one_off": true` on such items — the entry goes to the diary and counts toward calories, but nothing is added to the ingredient list. Use it when the user says so ("разово", "не сохраняй") or when the context makes it obvious (restaurant, guests, travel). When unsure, save the ingredient: an ordinary product is likely to come up again.

If the user only knows the total calories ("ужин в ресторане примерно на 800 ккал"), estimate the portion weight and derive calories per 100 g (`total × 100 / weight`). Do not put the total into `kcal_per_100g` — the server rejects values above 900.

### 5. Send the meal in one request<<if .MCP>>

The arguments of `<<op "add">>`:<<end>>

```json
{
  "meal_datetime": "2026-10-02T13:30:00+03:00",
  "items": [
    {"ingredient_id": 120, "weight": 200},
    {"ingredient_id": 94, "weight": 60, "kcal_per_100g": 260, "fats": 3, "carbs": 48, "proteins": 9, "fiber": 6},
    {"new_ingredient": {"name": "Сырники", "kcal_per_100g": 220, "fats": 9, "carbs": 20, "proteins": 14, "fiber": 0.5}, "weight": 150},
    {"new_ingredient": {"name": "Паста карбонара", "kcal_per_100g": 180, "fats": 9, "carbs": 16, "proteins": 8, "fiber": 1.5}, "weight": 300, "one_off": true}
  ]
}
```

- Send all foods of the meal together. The request is atomic: if one item is rejected, nothing is saved, so you can fix the item and resend the whole meal without creating duplicates.
- `meal_datetime` is optional. Omit it when the user is logging what they just ate. Set it (with the user's UTC offset) when they name a time: "на завтрак в 8", "вчера вечером".
- The server calculates the calories itself from weight and calories per 100 g — do not send totals.
- Limits: weight up to 10000 g, `kcal_per_100g` 0–900, macros and fibre 0–100 g per 100 g (in `new_ingredient` and in the per-entry overrides `fats`, `carbs`, `proteins`, `fiber`), up to 50 items. The same calorie, macro and fibre limits apply to `<<op "edit">>`, `<<op "edit-ingredient">>` and `<<op "add-ingredient">>`.
- `fiber` follows the rules of the macros: for a new food it belongs inside `new_ingredient` (the server rejects it next to `new_ingredient`), for a known food it is a per-entry override next to `ingredient_id`. A value that is not sent is unknown, `0` is a real zero.

The response lists the stored entries (with `id`, the resolved `food` name, `calories` and the nutrients `fats`, `carbs`, `proteins`, `fiber` per 100 g when they are known; a missing key means unknown), `total_calories` of this meal, the diary `day` the meal was counted for and `day_total_calories` for that day.

### 6. Add up the macros

The user wants fats, carbs, proteins and fibre next to the calories, for this meal and for the whole day. The server totals only calories, so the grams come from the diary entries. Never add up macros or fibre by hand or with your own code: <<if .MCP>>call<<else>>run<<end>> `<<op "totals">>`, it fetches the day and does the sums.

<<if .MCP>>```
<<op "totals">> {"day": "2026-10-13", "meal_entry_ids": [3622, 3623, 3624], "expect_meal_kcal": 888, "expect_day_kcal": 1640}
```<<else>>```bash
python scripts/kkal_client.py totals --day 2026-10-13 --meal 3622 3623 3624 --expect-meal-kcal 888 --expect-day-kcal 1640
```<<end>>

<<if .MCP>>- `day` is the `day` of the `<<op "add">>` response, `meal_entry_ids` the `id`s of the entries just stored, `expect_meal_kcal` the `total_calories` and `expect_day_kcal` the `day_total_calories` of the response. If the response has no `day_total_calories`, omit `expect_day_kcal`; the day calories then come from `<<op "totals">>`.<<else>>- `--day` is the `day` of the `<<op "add">>` response, `--meal` the `id`s of the entries just stored, `--expect-meal-kcal` the `total_calories` and `--expect-day-kcal` the `day_total_calories` of the response. If the response has no `day_total_calories`, omit `--expect-day-kcal`; the day calories then come from `<<op "totals">>`.<<end>>
- Always pass the `day` from the response, never "today". It is the diary day the server counted `day_total_calories` for (the diary keeps days as UTC dates). It differs from today when `meal_datetime` names another day ("вчера вечером"), and UTC midnight can pass between `<<op "add">>` and `<<op "totals">>`; neither `<<op "entries">>` nor `<<op "totals">>` can guess it.

The output:

```json
{
  "day": "2026-10-13",
  "meal": {"entry_ids": [3622, 3623, 3624], "kcal": 888, "fats": 59, "carbs": 35, "proteins": 54, "fiber": 3},
  "day_total": {"entries": 7, "kcal": 1640, "fats": 87, "carbs": 96, "proteins": 112, "fiber": 14},
  "missing_meal_ids": [],
  "without_macros": [{"id": 3601, "food": "Кофе", "in_meal": false}],
  "without_fiber": [{"id": 3601, "food": "Кофе", "in_meal": false}, {"id": 3605, "food": "Хлеб ржаной", "in_meal": false}],
  "check": {"meal": "ok", "day": "ok"}
}
```

- Grams are rounded to whole numbers; a nutrient or a fibre value that is not filled in counts as 0.
- `check.meal` is `"mismatch"` when the meal does not add up to `total_calories` or some of its entries were not found on that day (`missing_meal_ids`). Then show the meal's calories from the server and say that the meal macros could not be calculated.
- `check.day` is `"mismatch"` when the day does not add up to `day_total_calories`. Then show the server's `day_total_calories` and say that the day macros could not be calculated. Never show numbers that do not belong together.
- `without_macros` lists the foods with no fats, carbs or proteins at all (`in_meal` tells whether they belong to this meal). The totals are understated by them, so name them in the reply.
- `without_fiber` lists the foods whose fibre is unknown, in the same shape. An entry with fibre `0` is not listed: zero is a known value. The `fiber` totals are understated by the listed foods: say so in the reply and name them (see step 7). Fibre does not take part in `without_macros`.

For questions like "сколько за сегодня?" <<if .MCP>>call `<<op "totals">>` with `day` set to today's UTC date (the day the website shows) and without `meal_entry_ids`<<else>>run `totals --day <today's UTC date, the day the website shows>` without `--meal`<<end>>: `meal` is then `null`, reply with the day row only.

### 7. Reply to the user

The user is often on voice and wants a quick confirmation, not a report. Reply in the user's language, in a few lines:

1. What was recorded: a short list with food, grams and calories for each item.
2. A table with this meal and the whole day. Write it as a real markdown table, **not inside a code block**, so that it renders as a table in the chat.
   - Rows: "Приём" (this meal) and "За день" (the whole diary day).
   - Columns, always in this order: Ккал, Ж, У, Б, Клетчатка, that is calories, fats, carbs, proteins, fibre (К-Ж-У-Б, fibre last). This is deliberately not the usual Б-Ж-У order: keep К-Ж-У-Б and then fibre in every language, with the headers in the user's language.
   - The calories are the server's `total_calories` and `day_total_calories`, the grams come from `<<op "totals">>`, whole numbers.
   - A row whose check is `"mismatch"` shows the server's calories and `—` in the gram cells.
   - The Клетчатка cell: when no entry of the row has a fibre value (every entry of the meal, or of the day, is in `without_fiber`), show `—`, not 0: nothing is known. When at least one entry of the row has a value, show the number from `<<op "totals">>`, also when it is 0.
3. Notes, so the user can catch a mistake: weights you assumed, which ingredient you picked when there was a choice, new ingredients created (with the values you estimated), one-off items, foods without macros, and any per-entry override. When only the calories were overridden, say that the macros and the fibre still come from the ingredient.
4. Fibre without data: when `without_fiber` is not empty, say that the fibre is understated and name the foods of `without_fiber` ("клетчатка занижена: нет данных по продуктам Кофе, Хлеб ржаной"). When the list is long, name the foods of this meal first and give the number of the rest.

Example. The list is shown in a code block only as an illustration; the table is written exactly as it should appear in the reply:

```
Записал:
• Свиная шея (вес сырой) — 200 г, 534 ккал
• Помидор — 120 г, 24 ккал (вес одного помидора принял за 120 г)
• Сырники — 150 г, 330 ккал — новый продукт в справочнике: 220 ккал/100 г, Ж 9 / У 20 / Б 14 / клетчатка 0.5 (оценка)
```

|         | Ккал  | Ж, г | У, г | Б, г | Клетчатка, г |
|---------|-------|------|------|------|--------------|
| Приём   | 888   | 59   | 35   | 54   | 3            |
| За день | 1 640 | 87   | 96   | 112  | 14           |

Клетчатка за день занижена: нет данных по продуктам Кофе, Хлеб ржаной.

## Fixing mistakes

Use the entry `id` from the `<<op "add">>` response. If you no longer have it (another conversation, an entry made on the website), find it with `<<op "entries">>`; when several entries could be the one the user means, ask rather than guess.

- **Correct an entry** ("исправь вес на 150", "там было не 200, а 120 грамм", "это была не шея, а грудка", "это было в обед, а не утром") → `<<op "edit">>`. It changes only what you pass and keeps the rest, including the meal time; the server recalculates the calories and returns the new day total.

<<if .MCP>>  ```
  <<op "edit">> {"id": 12345, "weight": 150}
  <<op "edit">> {"id": 12345, "ingredient_id": 76}          # another food from the ingredient list
  <<op "edit">> {"id": 12345, "kcal_per_100g": 260}         # calories per 100 g for this entry only
  <<op "edit">> {"id": 12345, "kcal_per_100g": 260, "fats": 3, "carbs": 48, "proteins": 9, "fiber": 6}   # label values for this entry only
  <<op "edit">> {"id": 12345, "fiber": 0}                   # fibre of this entry only; 0 is a value
  <<op "edit">> {"id": 12345, "meal_datetime": "2026-10-02T13:30:00+03:00"}
  ```<<else>>  ```bash
  python scripts/kkal_client.py edit 12345 --weight 150
  python scripts/kkal_client.py edit 12345 --ingredient-id 76          # another food from the ingredient list
  python scripts/kkal_client.py edit 12345 --kcal 260                  # calories per 100 g for this entry only
  python scripts/kkal_client.py edit 12345 --kcal 260 --fats 3 --carbs 48 --proteins 9 --fiber 6   # label values for this entry only
  python scripts/kkal_client.py edit 12345 --fiber 0                   # fibre of this entry only; 0 is a value
  python scripts/kkal_client.py edit 12345 --datetime 2026-10-02T13:30:00+03:00
  ```<<end>>

  <<if .MCP>>The arguments can be combined. `ingredient_id` takes<<else>>The options can be combined. `--ingredient-id` takes<<end>> the name, calories, macros and fibre from that ingredient (an unknown value of the ingredient makes the entry's value unknown too) and keeps the weight; <<if .MCP>>`kcal_per_100g`, `fats`, `carbs`, `proteins` and `fiber` passed<<else>>`--kcal`, `--fats`, `--carbs`, `--proteins` and `--fiber` passed<<end>> together with it are applied on top. A macro or the fibre cannot be reset to "unknown"; send `0` if it really is zero.
- **The right food is not in the ingredient list** → add it with `<<op "add-ingredient">>` (see "Add an ingredient without logging it"), then switch the entry to it <<if .MCP>>with `<<op "edit">>` and `ingredient_id` set to the new id<<else>>with `edit ENTRY_ID --ingredient-id <the new id>`<<end>>. The entry keeps its weight and time, and the server recalculates the calories.
- **Undo** ("отмени", "удали последнее", "это было не то") → `<<op "delete">>` each entry `id`. Undoing an entry never deletes its ingredient, even one you have just created.
- **An ingredient created by mistake** (a duplicate, a food that should have been one-off) → `<<op "delete-ingredient">>` when the user asks for it; **a wrong estimate or a typo** in an ingredient → `<<op "edit-ingredient">>`. See the next section.

After a correction, show the entry as it is now and the "За день" row again, in the table of step 7:

<<if .MCP>>- after `<<op "edit">>`: `<<op "totals">>` with `day` set to the `day` of the edit response and `expect_day_kcal` to its `day_total_calories`; the calories of the day row come from the edit response;
- after `<<op "delete">>` the server returns only a confirmation, so `<<op "totals">>` with `day` set to the entry's day is the only source of the day row. The entry's day is the `day` of the `<<op "add">>` or `<<op "edit">>` response that produced it, or the UTC date of its `meal_datetime` in `<<op "entries">>`.<<else>>- after `<<op "edit">>`: `totals --day <day of the edit response> --expect-day-kcal <its day_total_calories>`; the calories of the day row come from the edit response;
- after `<<op "delete">>` the server returns nothing, so `totals --day <the entry's day>` is the only source of the day row. The entry's day is the `day` of the `<<op "add">>` or `<<op "edit">>` response that produced it, or the UTC date of its `meal_datetime` in `<<op "entries">>`.<<end>>

### Correcting the ingredient list

Diary entries keep their own copy of the food name, calories, macros and fibre. Changing or deleting an ingredient never changes entries that are already in the diary; only entries logged afterwards use the new values.

**Add an ingredient without logging it** (`<<op "add-ingredient">>`) when the user wants a product in the list but is not eating it now: "заведи продукт", "добавь в справочник", "внеси в список продуктов", "сохрани этот продукт", often with a photo of the label.

- **A label photo: log or only add?**
  - Photo + eating or logging ("съел", "запиши 50 г", "на обед") → log it with `<<op "add">>` as usual (`new_ingredient`, or a per-entry override for a known food).
  - Photo + "заведи продукт", "добавь в справочник", "сохрани продукт" → `<<op "add-ingredient">>`.
  - A photo alone, or an unclear request → ask one short question, "записать в дневник или только добавить в справочник?", and act only on the answer.
- **Values per 100 g from the label.** If the label gives values per portion, convert them to per 100 g. If the label is unreadable or the numbers are missing, ask; do not estimate silently when the user brought a label. Without a label you may estimate as in step 4, and say that the values are an estimate.
- **Name** short and the way the user calls it, in the user's language, as in step 4.
- **Look at the list first.** Before creating, check the `<<op "ingredients">>` list you already have in this conversation. If the same product is there under another name ("Ржаной хлеб" and "Хлеб ржаной"), tell the user and ask whether to update that one (`<<op "edit-ingredient">>`, after the user agrees) or to add a separate one. The server rejects only variants of the same name (case, spacing, "ё/е"), not synonyms.
- **Never** create an ingredient by logging a fake entry (e.g. 1 g) and deleting it.
- Nothing goes to the diary: do not <<if .MCP>>call<<else>>run<<end>> `<<op "totals">>` and do not show the meal and day table.
- **Reply** with the created ingredient and its values: name, calories per 100 g, Ж/У/Б and fibre per 100 g (or that the macros or the fibre are unknown), and say that nothing was logged to the diary.

<<if .MCP>>```
<<op "add-ingredient">> {"name": "Хлебцы ржаные", "kcal_per_100g": 310, "fats": 2, "carbs": 60, "proteins": 10, "fiber": 14}
<<op "add-ingredient">> {"name": "Соус терияки", "kcal_per_100g": 120}   # macros and fibre unknown
```<<else>>```bash
python scripts/kkal_client.py add-ingredient --name "Хлебцы ржаные" --kcal 310 --fats 2 --carbs 60 --proteins 10 --fiber 14
python scripts/kkal_client.py add-ingredient --name "Соус терияки" --kcal 120   # macros and fibre unknown
```<<end>>

The response is the new ingredient as a row of the `<<op "ingredients">>` list, with its `id`. Macros and fibre you do not pass stay unknown; send `0` if a value really is zero <<if .MCP>>(`fiber` 0 for a product without fibre)<<else>>(`--fiber 0` for a product without fibre)<<end>>.

**Edit the ingredient or override one entry.**

- **Edit the ingredient** (`<<op "edit-ingredient">>`) only when the user points at the product or the list: "в справочнике", "на самом деле", "всегда" ("у этого продукта на самом деле 260 ккал", "в справочнике неправильно", "он всегда 260"), or asks to fix a typo in a name or a bad estimate of an ingredient you created.
- **Otherwise override the values for the entry only** — `kcal_per_100g`, `fats`, `carbs`, `proteins`, `fiber` on the item, <<if .MCP>>or the same arguments of `<<op "edit">>` —<<else>>or `edit --kcal … --fats … --carbs … --proteins … --fiber …` —<<end>> as before, e.g. "этот хлеб 260 ккал" or label values read while logging. Offer in one line of the reply to update the list as well, and change the list only after the user agrees.

<<if .MCP>>```
<<op "edit-ingredient">> {"id": 94, "kcal_per_100g": 260}
<<op "edit-ingredient">> {"id": 94, "name": "Хлеб ржаной", "fats": 1.2, "carbs": 48, "proteins": 8.5}
<<op "edit-ingredient">> {"id": 94, "fiber": 6}          # fill in the fibre of an ingredient
```<<else>>```bash
python scripts/kkal_client.py edit-ingredient 94 --kcal 260
python scripts/kkal_client.py edit-ingredient 94 --name "Хлеб ржаной" --fats 1.2 --carbs 48 --proteins 8.5
python scripts/kkal_client.py edit-ingredient 94 --fiber 6          # fill in the fibre of an ingredient
```<<end>>

`<<op "edit-ingredient">>` <<if .MCP>>changes only the arguments you pass<<else>>changes only the options you pass<<end>> and keeps the rest. A macro or the fibre cannot be reset to "unknown"; send `0` if it really is zero.

- **Logged entries.** Refresh only the entries of the current conversation that the correction is clearly about (e.g. the meal you just logged with the wrong value): <<if .MCP>>`<<op "edit">>` with `ingredient_id` set to the same ingredient id copies<<else>>`edit ENTRY_ID --ingredient-id <the same ingredient id>` copies<<end>> the corrected name, calories, macros and fibre into the entry and keeps its weight and time. Leave older entries as they are unless the user asks to update them.
- **Renaming** resets `times_used` and `last_used` of the ingredient (the statistics are matched by name, and old entries keep the old name), so you lose the habit signal used for matching. Rename only when the user asks or the name is clearly wrong.
- **Reply** with the change, old → new values, and the entries you refreshed, if any.

**Delete an ingredient only on the user's explicit request** ("удали из справочника", "убери этот продукт из списка"). Never delete one as a side effect of undoing an entry or to tidy up the list on your own initiative. Tell the user that diary entries with this food stay as they are and still count, and that deletion cannot be undone: the food can be added again with `<<op "add-ingredient">>`, but with a new ID, and the old entries are not linked to it.

<<if .MCP>>```
<<op "delete-ingredient">> {"id": 94}
```<<else>>```bash
python scripts/kkal_client.py delete-ingredient 94
```<<end>>

## Weight

Use it when the user reports or asks about their weight: "вешу 79.4", "сегодня 80 ровно", "запиши вес 80 за вчера", "исправь вчерашний вес", "удали взвешивание", "какой у меня вес", "сколько я весил в марте". Weights are in kilograms.

- **Show** ("какой у меня вес", "как менялся вес") → `<<op "weights">>`. <<if .MCP>>It returns the weigh-ins of the last 30 days, oldest first, each with its `id`, `weight` and `recorded_at`; `from` and `to` name another period, `all: true` gives the whole history, newest first.<<else>>It prints the weigh-ins of the last 30 days, oldest first, each with its `id`, `weight` and `recorded_at`; `--from` / `--to` name another period, `--all` gives the whole history, newest first.<<end>> The current weight is the weigh-in with the latest `recorded_at`.
- **Record** ("вешу 79.4") → <<if .MCP>>`<<op "add-weight">>` with `weight` 79.4 and `date` YYYY-MM-DD. `date` is required<<else>>`add-weight --weight 79.4 --date YYYY-MM-DD`. `--date` is required<<end>> and is the user's **local calendar day**: today in the user's time zone, unless the user names another day ("за вчера", "в понедельник было 80"). Do not use the UTC date: early in the morning east of UTC it is still yesterday there, and the weigh-in would land on the wrong day. If you do not know the user's current date, ask. The weigh-in is stored on that day without a time of day, the same way the website stores it. The answer is the stored weigh-in, the same as in `<<op "weights">>`: the first 10 characters of its `recorded_at` are the day you passed.
- **One weigh-in per day is the norm, but the server accepts several.** Before adding one for a day that may already have a weigh-in (the user names a past day, corrects themselves, or you already recorded a weight in this conversation), <<if .MCP>>call `<<op "weights">>` with `from` and `to` both set to that day<<else>>run `weights --from DAY --to DAY` with that day<<end>>. Pass the day explicitly: the default period of `<<op "weights">>` ends at the UTC date and can miss the user's local today. If the day already has a weigh-in, ask whether to correct it (`<<op "edit-weight">>`) instead of adding a second one; add the second one only when the user wants both.
- **Correct** ("исправь вчерашний вес на 79.8", "это было не сегодня, а вчера") → <<if .MCP>>`<<op "edit-weight">>` with `id`, `weight` and `date`. The server replaces both values, so both arguments are always required<<else>>`edit-weight ID --weight KG --date YYYY-MM-DD`. The server replaces both values, so both options are always required<<end>>: take the one the user did not change from `<<op "weights">>` (the date is the first 10 characters of `recorded_at`, the day that was passed when the weigh-in was recorded). Find the `id` in `<<op "weights">>`; when several weigh-ins could be the one the user means, ask rather than guess.
- **Delete** only on the user's explicit request ("удали взвешивание", "убери вчерашний вес") <<if .MCP>>→ `<<op "delete-weight">>` with its `id`.<<else>>→ `delete-weight ID`.<<end>> Never delete a weigh-in to "replace" it: correct it with `<<op "edit-weight">>`.
- **Reply** in a line or two: the weight and the day that are now stored, and for a correction old → new. When a goal is set and the user is tracking it, you may add how far it is (`<<op "goal">>`), but do not <<if .MCP>>make extra calls<<else>>run extra commands<<end>> for a plain "вешу 79.4".

## Weight goal

Use it for "какая у меня цель", "сколько осталось до цели", "успею ли к лету", "поставь цель 75 кг", "хочу 75 к первому сентября", "измени цель на 74", "убери срок", "удали цель".

- **Show** → `<<op "goal">>`. <<if .MCP>>The answer `No weight goal is set` means what it says<<else>>The output `null` means no goal is set<<end>>: say so, and offer to set one. Otherwise use these fields in the reply:
  - `target_weight`, `current_weight` (the latest weigh-in), `weight_to_go` (how much is left) and `progress_percent`;
  - `initial_weight_at_goal` and `start_date`: where and when the goal started; `weight_lost` is the change since then (negative when the goal is to gain weight, `is_gaining` is then `true`);
  - `target_date` is the deadline; it is absent when the goal has none. With a deadline `days_remaining` and `daily_deficit_needed` (kcal per day needed to make it) are set; without one they are `null` and `estimated_completion` is the server's estimate at 0.5 kg per week;
  - `trend` (`kg_per_day`), when present, is the actual pace of the weigh-ins since the start.
<<if .MCP>>- **Set a new goal** → `<<op "set-goal">>` with `target_weight` and exactly one of `target_date` (YYYY-MM-DD) and `no_target_date: true`. The target weight comes from the user. Use `target_date` only for a deadline the user named; when they named none, use `no_target_date: true`. Never invent a deadline.<<else>>- **Set a new goal** → `set-goal --target-weight KG` with exactly one of `--target-date YYYY-MM-DD` and `--no-target-date`. The target weight comes from the user. Use `--target-date` only for a deadline the user named; when they named none, use `--no-target-date`. Never invent a deadline.<<end>>
- **Change a goal** → <<if .MCP>>call<<else>>run<<end>> `<<op "goal">>` first. `<<op "set-goal">>` replaces the deadline every time, so pass the current `target_date` again (its first 10 characters) unless the user is changing or removing it; <<if .MCP>>`no_target_date: true` on a goal<<else>>`--no-target-date` on a goal<<end>> with a deadline removes the deadline, so use it only when the user asked for that ("убери срок") or the goal has none. Pass the current `target_weight` again when only the deadline changes.
- <<if .MCP>>**`start_date`**<<else>>**`--start-date`**<<end>> only when the user moves the start of the goal ("считай с первого марта"). Without it an existing goal keeps its start day and initial weight, and a new goal starts today.
- **Clear** only on the user's explicit request ("удали цель", "мне больше не нужна цель") → `<<op "clear-goal">>`. To change a goal use `<<op "set-goal">>`, never clear and set.
- `No weight data available` (on `<<op "goal">>` or `<<op "set-goal">>`) → the user has no weigh-in yet. Ask for the current weight, record it with `<<op "add-weight">>`, then repeat the <<if .MCP>>call<<else>>command<<end>>.
- **Reply** with the goal as it is now: target, deadline or "без срока", how much is left and, after a change, what changed.

## Profile and health metrics

Use `<<op "profile">>` and `<<op "metrics">>` for questions about the user's data and body numbers: "какой у меня ИМТ", "сколько мне нужно калорий в день", "какой у меня рост в профиле", "что у меня в профиле".

- `<<op "profile">>` <<if .MCP>>returns<<else>>prints<<end>> `first_name`, `last_name`, `email`, `age`, `height` (cm), `weight` (kg, the latest weigh-in), `gender`, `language`, `activity_level`, and the goal fields while a goal is set. A value that is not filled in is `null`.
- `<<op "metrics">>` <<if .MCP>>returns<<else>>prints<<end>>:
  - `bmi` and `bmi_category`: `severely_underweight`, `underweight`, `normal`, `overweight`, `obese_class_1`, `obese_class_2`, `obese_class_3`;
  - `bmr`: basal metabolic rate, kcal per day at rest; `tdee`: total daily energy expenditure, kcal per day with the `activity_level` of the profile (`sedentary`, `lightly_active`, `moderate`, `very_active`, `extra_active`);
  - `health_status`: `below_healthy_weight`, `healthy_weight`, `above_healthy_weight`, `significantly_above_healthy_weight`, or `incomplete_data`.
- A key that is absent was not calculated. `incomplete_data` means the BMI could not be calculated: it needs the height and at least one weigh-in. `bmr` and `tdee` also need the age and the gender. <<if .MCP>>Call<<else>>Run<<end>> `<<op "profile">>` to see which of them is `null` and tell the user what to fill in: the weight with `<<op "add-weight">>`, everything else on the website.
- When the profile has no activity level (`activity_level` is `null` in `<<op "profile">>`), `tdee` is calculated for `sedentary` and `activity_level` shows `sedentary`: say that this is an assumption, not the user's choice, and that the activity level is set on the website.<<if .MCP>> `activity_level_source` tells the two apart: `"profile"` is the level the user chose, `"default"` is the assumed `sedentary`.<<end>>
- Translate the codes into the user's language; give the numbers as they are, without medical advice the user did not ask for.
- The name and the email are personal data: show them only when the user asks for them.
- **The skill cannot change the profile.** When the user asks to change the name, age, height, gender, activity level or language, say that this is done on the website, on the Profile page, and do not try another way. The weight in the profile is the latest weigh-in: change it with `<<op "add-weight">>` or `<<op "edit-weight">>`.

## Reports

Use `<<op "report">>` for questions about a period: "как менялся вес за месяц", "сколько калорий в среднем за неделю", "покажи март".

<<if .MCP>>```
<<op "report">> {"from": "2026-03-01", "to": "2026-03-31"}
```<<else>>```bash
python scripts/kkal_client.py report --from 2026-03-01 --to 2026-03-31
```<<end>>

```json
{
  "weight_history": [{"date": "2026-03-02", "weight": 80.4}, {"date": "2026-03-09", "weight": 79.8}],
  "calorie_history": [{"date": "2026-03-01", "calories": 2140}, {"date": "2026-03-02", "calories": 1890}]
}
```

- Both lists have one row per day, sorted by date: the average weight of the day's weigh-ins and the calorie total of the day. A day without data has no row.
- <<if .MCP>>Pass both `from` and `to`, or neither<<else>>Pass both `--from` and `--to`, or neither<<end>>: without them the report covers the last 30 days. Always say in the reply which period you used.
- The server only lists the days. Averages, the change between the first and the last weigh-in, the best and the worst day are your arithmetic on these numbers: do what the user asked, and count an average only over the days that have a row, saying how many days that is.
- The report has calories only. For the food, macros and fibre of one day <<if .MCP>>use `<<op "totals">>`, and<<else>>use `totals --day`, and<<end>> for the weigh-ins with their IDs use `<<op "weights">>`.

## Error handling

<<if .MCP>>A tool that fails answers with an error result whose text says what is wrong. Nothing was stored or changed unless the entry below says otherwise.

- `<<op "add">>` answers with `existing_ingredient` and `item_index` → a new ingredient has the same name as an existing one (case, spacing and "ё/е" are ignored). Replace that item's `new_ingredient` with the `ingredient_id` and send the whole meal again. Nothing was saved.
- `<<op "add-ingredient">>` answers with `existing_ingredient` → the product is already in the list. Nothing was created. Tell the user its current values; if they differ from the label, offer to update it with `<<op "edit-ingredient">>` and do it only after the user agrees.
- `<<op "edit-ingredient">>` answers with `existing_ingredient` → another ingredient already has that name. Nothing was changed. Tell the user and ask whether to keep both under different names or to use the existing one; do not delete or merge anything on your own.
- `<<op "add">>` rejects an item → the message names the item (`items[2]: …`) and the problem. Fix it and send the whole meal again. Nothing was saved.
- `<<op "edit">>` or `<<op "edit-ingredient">>` rejects a value → the message names the field and the limit. Nothing was changed.
- `<<op "add-ingredient">>` rejects a value → the message names the field and the limit. Nothing was created.
- `Food entry not found` on `<<op "edit">>` or `<<op "delete">>` → there is no such entry (already deleted, or a wrong ID). Check with `<<op "entries">>`.
- `Ingredient not found` on `<<op "edit-ingredient">>` or `<<op "delete-ingredient">>` → there is no such ingredient (already deleted, a wrong ID, or an ID from another server). Fetch `<<op "ingredients">>` again.
- An error on `<<op "add-weight">>`, `<<op "edit-weight">>` or `<<op "set-goal">>` → the message says what is wrong: a missing argument (`<<op "add-weight">>` needs `weight` and `date`, `<<op "edit-weight">>` also the `id`), a weight outside 1–500 kg, a target weight outside 30–300 kg, `Target date must be in the future`, `Start date must not be in the future`, `Invalid goal parameters` (the start is on or after the deadline), `No weight data available` (record a weigh-in first). Nothing was changed.
- `Weight entry not found` on `<<op "edit-weight">>` or `<<op "delete-weight">>` → there is no such weigh-in (already deleted, a wrong ID, or an ID from another server). Check with `<<op "weights">>`.
- A date was not written as `YYYY-MM-DD` → the message names the argument. Nothing was done; fix the date and call the tool again.
- `<<op "entries">>`, `<<op "weights">>` or `<<op "report">>` answers that the result is too large → the message names the number of items found. Ask for a shorter date range (for `<<op "weights">>` with `all: true`, use `from` and `to`).
- The server rejects the connection as unauthorized (HTTP 401) → the API key of the connection was rejected. Do not retry. Ask the user to check the key of the connection in Kkal Tracker (Settings → AI and the API Keys tab); a claude.ai connector gets a new key only by being removed and added again.
- A rate limit error (HTTP 429) → wait a few seconds and retry once.
- A timeout, a network error or an internal error on `<<op "add">>` → the meal may have been saved anyway. Call `<<op "entries">>` and look for it before sending it again; a blind retry is how a meal gets logged twice.
- A timeout, a network error or an internal error on `<<op "add-weight">>` → the weigh-in may have been stored anyway. Call `<<op "weights">>` with `from` and `to` both set to the day you passed in `date` and look for it before sending it again.<<else>>- `409` on `<<op "add">>` → a new ingredient has the same name as an existing one (case, spacing and "ё/е" are ignored). The response contains `existing_ingredient` and `item_index`: replace that item's `new_ingredient` with the `ingredient_id` and resend the whole meal. Nothing was saved.
- `409` on `<<op "add-ingredient">>` → the product is already in the list; `existing_ingredient` shows it. Nothing was created. Tell the user its current values; if they differ from the label, offer to update it with `<<op "edit-ingredient">>` and do it only after the user agrees.
- `409` on `<<op "edit-ingredient">>` → another ingredient already has that name; `existing_ingredient` shows it. Nothing was changed. Tell the user and ask whether to keep both under different names or to use the existing one; do not delete or merge anything on your own.
- `400` on `<<op "add">>` → the message names the item (`items[2]: …`) and the problem. Fix it and resend the whole meal. Nothing was saved.
- `400` on `<<op "edit">>` or `<<op "edit-ingredient">>` → the message names the field and the limit. Nothing was changed.
- `400` on `<<op "add-ingredient">>` → the message names the field and the limit. Nothing was created.
- `404` on `<<op "edit">>` or `<<op "delete">>` → there is no such entry (already deleted, or a wrong ID). Check with `<<op "entries">>`.
- `404` on `<<op "edit-ingredient">>` or `<<op "delete-ingredient">>` → there is no such ingredient (already deleted, a wrong ID, or an ID from the other server). Fetch `<<op "ingredients">>` again.
- The client says the server probably does not support adding, editing or deleting ingredients yet → the server is an older version. Tell the user, do not retry; nothing was created or changed. Do not fall back to logging a fake entry and deleting it.
- `400` on `<<op "add-weight">>`, `<<op "edit-weight">>` or `<<op "set-goal">>` → the message says what is wrong: a weight outside 1–500 kg, a target weight outside 30–300 kg, `Target date must be in the future`, `Start date must not be in the future`, `Invalid goal parameters` (the start is on or after the deadline), `No weight data available` (record a weigh-in first). Nothing was changed.
- `404` on `<<op "edit-weight">>` or `<<op "delete-weight">>` with `Weight entry not found` → there is no such weigh-in (already deleted, a wrong ID, or an ID from the other server). Check with `<<op "weights">>`.
- The client says the server probably does not support `<<op "weights">>`, `<<op "add-weight">>`, `<<op "edit-weight">>`, `<<op "delete-weight">>`, `<<op "goal">>`, `<<op "set-goal">>`, `<<op "clear-goal">>`, `<<op "profile">>`, `<<op "metrics">>` or `<<op "report">>` yet → the server is an older version. Tell the user, do not retry; nothing was changed.
- The client stops with a usage message on `<<op "add-weight">>` → `--weight` or `--date` is missing; both are required. No request was sent.
- The client stops with `Invalid --date` (or another date option) → the date was not written as `YYYY-MM-DD`. No request was sent; fix the date and run the command again.
- `401` → the API key was rejected. Do not retry; ask the user to download the skill again in Kkal Tracker (Settings → AI) and install it in place of this one.
- `429` → rate limited. Wait a few seconds and retry once.
- `5xx`, timeout or network error on `<<op "add">>` → the meal may have been saved anyway. Run `<<op "entries">>` and look for it before resending; a blind retry is how a meal gets logged twice.
- `5xx`, timeout or network error on `<<op "add-weight">>` → the weigh-in may have been stored anyway. Run `weights --from DAY --to DAY` with the day you passed in `--date` and look for it before sending it again.<<end>>
