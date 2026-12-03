---
name: kkal-tracker-food-log
description: "Record what the user ate or drank into their Kkal Tracker food diary. Use it when the user tells what they ate, dictates a meal or snack, lists foods with weights, or asks to log, add or save food or calories, including voice-dictated phrases like \"съел 200 г курицы и помидор\", \"запиши обед\", \"I had two eggs and toast\". Also use it to correct or delete an entry, to add an ingredient to the list without logging it (e.g. a label photo), to fix or delete one, and to check what is logged today. It also records and corrects weigh-ins, shows and manages the weight goal, and shows the profile, health metrics (BMI, BMR, TDEE) and weight and calorie reports: \"вешу 79.4\", \"сколько до цели\", \"какой у меня ИМТ\". The user need not name Kkal Tracker. Edit or delete an entry, ingredient or weigh-in only with the tools of the server that created it."
---

# Kkal Tracker: food diary logging

This skill writes meals into the user's Kkal Tracker diary. The user usually dictates by voice: one phrase may contain several foods, the names are approximate, and weights may be missing. Your job is to turn that phrase into exact diary entries without making the user repeat themselves.

Logging food is the main job and most of this document. The skill also covers the rest of the user's tracker, each in its own section below: weigh-ins (record, correct, delete), the weight goal (show, set, change, clear), the profile and the health metrics (show only) and reports of weight and calories over a period.

The server is deliberately strict: it never guesses. Every food you send is either an ingredient the user already has (referenced by `ingredient_id`) or an explicitly described new food. Choosing between the two is your part of the work.

## One server, one tracker

This skill is served by the Kkal Tracker MCP server whose tools you call, together with those tools, so it always matches the server and needs no installation or update.

- Use only the tools of the server that served this skill.
- Every ID (diary entry, ingredient, weigh-in) belongs to that server. When two Kkal Tracker servers are connected, never pass an ID that came from one of them to a tool of the other: the same number is a different, unrelated record there.
- If you cannot tell where an entry, an ingredient or a weigh-in came from, find it with `list_entries`, `list_ingredients` or `list_weights` before changing anything, and ask the user when it is still unclear.

## Tools

The skill works through the tools of this MCP server. The connection is already authenticated with the user's API key: there is nothing to configure, and you never see, ask for or print a key.

- Requests are rate limited per user. A normal logging takes three calls: `list_ingredients`, `add_meal` and `get_totals`; the weight, goal, profile, metrics and report tools take one call each.
- A result has a size limit. `list_ingredients` then returns the first part of the list and says so in its last line (see step 1); `list_entries`, `list_weights` and `get_report` return an error that names the number of items found: ask for a shorter date range.
- Every date argument is a calendar date written as `YYYY-MM-DD`; anything else is rejected before the tool does anything.

Food diary and ingredient list:

- `list_ingredients` — the user's ingredient list
- `add_meal` — store a meal
- `list_entries` — diary entries with IDs: today (UTC) without arguments, or `from` and `to`
- `get_totals` — meal and day macros and fibre
- `edit_entry` — correct an entry
- `delete_entry` — delete an entry
- `add_ingredient` — add an ingredient without logging it
- `edit_ingredient` — correct an ingredient of the list
- `delete_ingredient` — delete an ingredient of the list

Weight, weight goal, profile, health metrics and reports:

- `list_weights` — weigh-ins of the last 30 days with IDs; `from` and `to` for another period, `all: true` for the whole history, newest first
- `add_weight` — a weigh-in; `date` is the user's local day, always required
- `edit_weight` — correct a weigh-in: always both values
- `delete_weight` — delete a weigh-in
- `get_goal` — progress of the weight goal
- `set_goal` — set or change the goal, with or without a deadline
- `clear_goal` — remove the goal
- `get_profile` — the profile (read-only)
- `get_metrics` — BMI, BMR, TDEE
- `get_report` — weight and calories per day: the last 30 days without arguments, or `from` and `to`

The version of this skill is 2026-12-03. The server delivers the skill together with the tools, so it is always the current one. When the user asks which version of the skill is in use, tell them this version.

## Workflow

### 1. Fetch the ingredient list

Call `list_ingredients` before logging. The user keeps adding foods through the website, so fetch the list fresh at the start of every conversation rather than relying on memory. Within one conversation the list you already have stays valid — the `add_meal` and `add_ingredient` responses give you the IDs of anything you create yourself.

The output is a tab-separated table sorted by how often the user logs each food:

```
id   name                      kcal_per_100g  fats  carbs  proteins  fiber  times_used  last_used
75   Помидор                   20             0.2   4.2    0.6       1.2    314         2026-10-02
120  Свиная шея (вес сырой)    267            22.5  -      16        0      61          2026-09-30
94   Хлеб ржаной               250            1     50     8         -      40          2026-10-01
```

`fats`, `carbs`, `proteins` and `fiber` are grams per 100 g. `fiber` is dietary fibre (клетчатка). `-` means the value is unknown, which is not the same as `0`: meat has `0` fibre, while `-` only says that nobody has filled it in yet.

When the list is too long for one result, its last line says that the list is incomplete and how many of the rows are shown. Call `list_ingredients` again with `offset` set to the number of rows you already have, until you have them all: a food must not be treated as new before the whole list was checked.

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

If the user states a calorie value for a known food that differs from the list ("этот хлеб 260 ккал"), keep the `ingredient_id` and add `kcal_per_100g` to the item: it overrides the value for this entry only. When they read the label values ("на упаковке 260 ккал, Ж 3, У 48, Б 9, клетчатка 6"), override the calories, the macros and the fibre together: `kcal_per_100g`, `fats`, `carbs`, `proteins` and `fiber` (grams per 100 g) on the item; leave out `fiber` when the label does not state it. Each value you send replaces the ingredient's value for this entry only; the ones you do not send come from the ingredient (a fibre the ingredient does not have stays unknown in the entry). If the user gives only the calories, override only `kcal_per_100g` and say in the reply that the macros and the fibre still come from the ingredient. Offer in one line of the reply to update the value in the ingredient list as well, and change the list only after the user agrees (see "Correcting the ingredient list"). When the user points at the product itself ("у этого хлеба на самом деле 260 ккал", "он всегда 260"), correct the ingredient first with `edit_ingredient` and then log it without an override.

### 4. New foods

When nothing in the list fits, create the food instead of interrogating the user:

- Use the numbers the user gave (from a package, a menu) when there are any.
- Otherwise estimate calories, fats, carbs, proteins and fibre (`fiber`) **per 100 g** from general nutrition knowledge. Always estimate the fibre together with the rest: send `0` for foods that have none (meat, fish, eggs, oil, most dairy), never leave it out of a new food.
- When the values come from a label, take the fibre from the label when it states one ("клетчатка", "пищевые волокна", "fibre"); when the label has no fibre line, estimate it and say so.
- Name it short and the way the user calls it, in the user's language. It becomes a permanent entry in their list, so "Сырники" is better than "сырники домашние которые я ел сегодня".
- Always tell the user in the reply that a new ingredient was created and with which values, so they can correct a bad estimate.

**One-off foods.** Some foods will never be logged again: a restaurant dish, food at a party, something bought on a trip. Saving each of them would clutter the ingredient list and make future matching harder. Set `"one_off": true` on such items — the entry goes to the diary and counts toward calories, but nothing is added to the ingredient list. Use it when the user says so ("разово", "не сохраняй") or when the context makes it obvious (restaurant, guests, travel). When unsure, save the ingredient: an ordinary product is likely to come up again.

If the user only knows the total calories ("ужин в ресторане примерно на 800 ккал"), estimate the portion weight and derive calories per 100 g (`total × 100 / weight`). Do not put the total into `kcal_per_100g` — the server rejects values above 900.

### 5. Send the meal in one request

The arguments of `add_meal`:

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
- Limits: weight up to 10000 g, `kcal_per_100g` 0–900, macros and fibre 0–100 g per 100 g (in `new_ingredient` and in the per-entry overrides `fats`, `carbs`, `proteins`, `fiber`), up to 50 items. The same calorie, macro and fibre limits apply to `edit_entry`, `edit_ingredient` and `add_ingredient`.
- `fiber` follows the rules of the macros: for a new food it belongs inside `new_ingredient` (the server rejects it next to `new_ingredient`), for a known food it is a per-entry override next to `ingredient_id`. A value that is not sent is unknown, `0` is a real zero.

The response lists the stored entries (with `id`, the resolved `food` name, `calories` and the nutrients `fats`, `carbs`, `proteins`, `fiber` per 100 g when they are known; a missing key means unknown), `total_calories` of this meal, the diary `day` the meal was counted for and `day_total_calories` for that day.

### 6. Add up the macros

The user wants fats, carbs, proteins and fibre next to the calories, for this meal and for the whole day. The server totals only calories, so the grams come from the diary entries. Never add up macros or fibre by hand or with your own code: call `get_totals`, it fetches the day and does the sums.

```
get_totals {"day": "2026-10-13", "meal_entry_ids": [3622, 3623, 3624], "expect_meal_kcal": 888, "expect_day_kcal": 1640}
```

- `day` is the `day` of the `add_meal` response, `meal_entry_ids` the `id`s of the entries just stored, `expect_meal_kcal` the `total_calories` and `expect_day_kcal` the `day_total_calories` of the response. If the response has no `day_total_calories`, omit `expect_day_kcal`; the day calories then come from `get_totals`.
- Always pass the `day` from the response, never "today". It is the diary day the server counted `day_total_calories` for (the diary keeps days as UTC dates). It differs from today when `meal_datetime` names another day ("вчера вечером"), and UTC midnight can pass between `add_meal` and `get_totals`; neither `list_entries` nor `get_totals` can guess it.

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

For questions like "сколько за сегодня?" call `get_totals` with `day` set to today's UTC date (the day the website shows) and without `meal_entry_ids`: `meal` is then `null`, reply with the day row only.

### 7. Reply to the user

The user is often on voice and wants a quick confirmation, not a report. Reply in the user's language, in a few lines:

1. What was recorded: a short list with food, grams and calories for each item.
2. A table with this meal and the whole day. Write it as a real markdown table, **not inside a code block**, so that it renders as a table in the chat.
   - Rows: "Приём" (this meal) and "За день" (the whole diary day).
   - Columns, always in this order: Ккал, Ж, У, Б, Клетчатка, that is calories, fats, carbs, proteins, fibre (К-Ж-У-Б, fibre last). This is deliberately not the usual Б-Ж-У order: keep К-Ж-У-Б and then fibre in every language, with the headers in the user's language.
   - The calories are the server's `total_calories` and `day_total_calories`, the grams come from `get_totals`, whole numbers.
   - A row whose check is `"mismatch"` shows the server's calories and `—` in the gram cells.
   - The Клетчатка cell: when no entry of the row has a fibre value (every entry of the meal, or of the day, is in `without_fiber`), show `—`, not 0: nothing is known. When at least one entry of the row has a value, show the number from `get_totals`, also when it is 0.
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

Use the entry `id` from the `add_meal` response. If you no longer have it (another conversation, an entry made on the website), find it with `list_entries`; when several entries could be the one the user means, ask rather than guess.

- **Correct an entry** ("исправь вес на 150", "там было не 200, а 120 грамм", "это была не шея, а грудка", "это было в обед, а не утром") → `edit_entry`. It changes only what you pass and keeps the rest, including the meal time; the server recalculates the calories and returns the new day total.

  ```
  edit_entry {"id": 12345, "weight": 150}
  edit_entry {"id": 12345, "ingredient_id": 76}          # another food from the ingredient list
  edit_entry {"id": 12345, "kcal_per_100g": 260}         # calories per 100 g for this entry only
  edit_entry {"id": 12345, "kcal_per_100g": 260, "fats": 3, "carbs": 48, "proteins": 9, "fiber": 6}   # label values for this entry only
  edit_entry {"id": 12345, "fiber": 0}                   # fibre of this entry only; 0 is a value
  edit_entry {"id": 12345, "meal_datetime": "2026-10-02T13:30:00+03:00"}
  ```

  The arguments can be combined. `ingredient_id` takes the name, calories, macros and fibre from that ingredient (an unknown value of the ingredient makes the entry's value unknown too) and keeps the weight; `kcal_per_100g`, `fats`, `carbs`, `proteins` and `fiber` passed together with it are applied on top. A macro or the fibre cannot be reset to "unknown"; send `0` if it really is zero.
- **The right food is not in the ingredient list** → add it with `add_ingredient` (see "Add an ingredient without logging it"), then switch the entry to it with `edit_entry` and `ingredient_id` set to the new id. The entry keeps its weight and time, and the server recalculates the calories.
- **Undo** ("отмени", "удали последнее", "это было не то") → `delete_entry` each entry `id`. Undoing an entry never deletes its ingredient, even one you have just created.
- **An ingredient created by mistake** (a duplicate, a food that should have been one-off) → `delete_ingredient` when the user asks for it; **a wrong estimate or a typo** in an ingredient → `edit_ingredient`. See the next section.

After a correction, show the entry as it is now and the "За день" row again, in the table of step 7:

- after `edit_entry`: `get_totals` with `day` set to the `day` of the edit response and `expect_day_kcal` to its `day_total_calories`; the calories of the day row come from the edit response;
- after `delete_entry` the server returns only a confirmation, so `get_totals` with `day` set to the entry's day is the only source of the day row. The entry's day is the `day` of the `add_meal` or `edit_entry` response that produced it, or the UTC date of its `meal_datetime` in `list_entries`.

### Correcting the ingredient list

Diary entries keep their own copy of the food name, calories, macros and fibre. Changing or deleting an ingredient never changes entries that are already in the diary; only entries logged afterwards use the new values.

**Add an ingredient without logging it** (`add_ingredient`) when the user wants a product in the list but is not eating it now: "заведи продукт", "добавь в справочник", "внеси в список продуктов", "сохрани этот продукт", often with a photo of the label.

- **A label photo: log or only add?**
  - Photo + eating or logging ("съел", "запиши 50 г", "на обед") → log it with `add_meal` as usual (`new_ingredient`, or a per-entry override for a known food).
  - Photo + "заведи продукт", "добавь в справочник", "сохрани продукт" → `add_ingredient`.
  - A photo alone, or an unclear request → ask one short question, "записать в дневник или только добавить в справочник?", and act only on the answer.
- **Values per 100 g from the label.** If the label gives values per portion, convert them to per 100 g. If the label is unreadable or the numbers are missing, ask; do not estimate silently when the user brought a label. Without a label you may estimate as in step 4, and say that the values are an estimate.
- **Name** short and the way the user calls it, in the user's language, as in step 4.
- **Look at the list first.** Before creating, check the `list_ingredients` list you already have in this conversation. If the same product is there under another name ("Ржаной хлеб" and "Хлеб ржаной"), tell the user and ask whether to update that one (`edit_ingredient`, after the user agrees) or to add a separate one. The server rejects only variants of the same name (case, spacing, "ё/е"), not synonyms.
- **Never** create an ingredient by logging a fake entry (e.g. 1 g) and deleting it.
- Nothing goes to the diary: do not call `get_totals` and do not show the meal and day table.
- **Reply** with the created ingredient and its values: name, calories per 100 g, Ж/У/Б and fibre per 100 g (or that the macros or the fibre are unknown), and say that nothing was logged to the diary.

```
add_ingredient {"name": "Хлебцы ржаные", "kcal_per_100g": 310, "fats": 2, "carbs": 60, "proteins": 10, "fiber": 14}
add_ingredient {"name": "Соус терияки", "kcal_per_100g": 120}   # macros and fibre unknown
```

The response is the new ingredient as a row of the `list_ingredients` list, with its `id`. Macros and fibre you do not pass stay unknown; send `0` if a value really is zero (`fiber` 0 for a product without fibre).

**Edit the ingredient or override one entry.**

- **Edit the ingredient** (`edit_ingredient`) only when the user points at the product or the list: "в справочнике", "на самом деле", "всегда" ("у этого продукта на самом деле 260 ккал", "в справочнике неправильно", "он всегда 260"), or asks to fix a typo in a name or a bad estimate of an ingredient you created.
- **Otherwise override the values for the entry only** — `kcal_per_100g`, `fats`, `carbs`, `proteins`, `fiber` on the item, or the same arguments of `edit_entry` — as before, e.g. "этот хлеб 260 ккал" or label values read while logging. Offer in one line of the reply to update the list as well, and change the list only after the user agrees.

```
edit_ingredient {"id": 94, "kcal_per_100g": 260}
edit_ingredient {"id": 94, "name": "Хлеб ржаной", "fats": 1.2, "carbs": 48, "proteins": 8.5}
edit_ingredient {"id": 94, "fiber": 6}          # fill in the fibre of an ingredient
```

`edit_ingredient` changes only the arguments you pass and keeps the rest. A macro or the fibre cannot be reset to "unknown"; send `0` if it really is zero.

- **Logged entries.** Refresh only the entries of the current conversation that the correction is clearly about (e.g. the meal you just logged with the wrong value): `edit_entry` with `ingredient_id` set to the same ingredient id copies the corrected name, calories, macros and fibre into the entry and keeps its weight and time. Leave older entries as they are unless the user asks to update them.
- **Renaming** resets `times_used` and `last_used` of the ingredient (the statistics are matched by name, and old entries keep the old name), so you lose the habit signal used for matching. Rename only when the user asks or the name is clearly wrong.
- **Reply** with the change, old → new values, and the entries you refreshed, if any.

**Delete an ingredient only on the user's explicit request** ("удали из справочника", "убери этот продукт из списка"). Never delete one as a side effect of undoing an entry or to tidy up the list on your own initiative. Tell the user that diary entries with this food stay as they are and still count, and that deletion cannot be undone: the food can be added again with `add_ingredient`, but with a new ID, and the old entries are not linked to it.

```
delete_ingredient {"id": 94}
```

## Weight

Use it when the user reports or asks about their weight: "вешу 79.4", "сегодня 80 ровно", "запиши вес 80 за вчера", "исправь вчерашний вес", "удали взвешивание", "какой у меня вес", "сколько я весил в марте". Weights are in kilograms.

- **Show** ("какой у меня вес", "как менялся вес") → `list_weights`. It returns the weigh-ins of the last 30 days, oldest first, each with its `id`, `weight` and `recorded_at`; `from` and `to` name another period, `all: true` gives the whole history, newest first. The current weight is the weigh-in with the latest `recorded_at`.
- **Record** ("вешу 79.4") → `add_weight` with `weight` 79.4 and `date` YYYY-MM-DD. `date` is required and is the user's **local calendar day**: today in the user's time zone, unless the user names another day ("за вчера", "в понедельник было 80"). Do not use the UTC date: early in the morning east of UTC it is still yesterday there, and the weigh-in would land on the wrong day. If you do not know the user's current date, ask. The weigh-in is stored on that day without a time of day, the same way the website stores it. The answer is the stored weigh-in, the same as in `list_weights`: the first 10 characters of its `recorded_at` are the day you passed.
- **One weigh-in per day is the norm, but the server accepts several.** Before adding one for a day that may already have a weigh-in (the user names a past day, corrects themselves, or you already recorded a weight in this conversation), call `list_weights` with `from` and `to` both set to that day. Pass the day explicitly: the default period of `list_weights` ends at the UTC date and can miss the user's local today. If the day already has a weigh-in, ask whether to correct it (`edit_weight`) instead of adding a second one; add the second one only when the user wants both.
- **Correct** ("исправь вчерашний вес на 79.8", "это было не сегодня, а вчера") → `edit_weight` with `id`, `weight` and `date`. The server replaces both values, so both arguments are always required: take the one the user did not change from `list_weights` (the date is the first 10 characters of `recorded_at`, the day that was passed when the weigh-in was recorded). Find the `id` in `list_weights`; when several weigh-ins could be the one the user means, ask rather than guess.
- **Delete** only on the user's explicit request ("удали взвешивание", "убери вчерашний вес") → `delete_weight` with its `id`. Never delete a weigh-in to "replace" it: correct it with `edit_weight`.
- **Reply** in a line or two: the weight and the day that are now stored, and for a correction old → new. When a goal is set and the user is tracking it, you may add how far it is (`get_goal`), but do not make extra calls for a plain "вешу 79.4".

## Weight goal

Use it for "какая у меня цель", "сколько осталось до цели", "успею ли к лету", "поставь цель 75 кг", "хочу 75 к первому сентября", "измени цель на 74", "убери срок", "удали цель".

- **Show** → `get_goal`. The answer `No weight goal is set` means what it says: say so, and offer to set one. Otherwise use these fields in the reply:
  - `target_weight`, `current_weight` (the latest weigh-in), `weight_to_go` (how much is left) and `progress_percent`;
  - `initial_weight_at_goal` and `start_date`: where and when the goal started; `weight_lost` is the change since then (negative when the goal is to gain weight, `is_gaining` is then `true`);
  - `target_date` is the deadline; it is absent when the goal has none. With a deadline `days_remaining` and `daily_deficit_needed` (kcal per day needed to make it) are set; without one they are `null` and `estimated_completion` is the server's estimate at 0.5 kg per week;
  - `trend` (`kg_per_day`), when present, is the actual pace of the weigh-ins since the start.
- **Set a new goal** → `set_goal` with `target_weight` and exactly one of `target_date` (YYYY-MM-DD) and `no_target_date: true`. The target weight comes from the user. Use `target_date` only for a deadline the user named; when they named none, use `no_target_date: true`. Never invent a deadline.
- **Change a goal** → call `get_goal` first. `set_goal` replaces the deadline every time, so pass the current `target_date` again (its first 10 characters) unless the user is changing or removing it; `no_target_date: true` on a goal with a deadline removes the deadline, so use it only when the user asked for that ("убери срок") or the goal has none. Pass the current `target_weight` again when only the deadline changes.
- **`start_date`** only when the user moves the start of the goal ("считай с первого марта"). Without it an existing goal keeps its start day and initial weight, and a new goal starts today.
- **Clear** only on the user's explicit request ("удали цель", "мне больше не нужна цель") → `clear_goal`. To change a goal use `set_goal`, never clear and set.
- `No weight data available` (on `get_goal` or `set_goal`) → the user has no weigh-in yet. Ask for the current weight, record it with `add_weight`, then repeat the call.
- **Reply** with the goal as it is now: target, deadline or "без срока", how much is left and, after a change, what changed.

## Profile and health metrics

Use `get_profile` and `get_metrics` for questions about the user's data and body numbers: "какой у меня ИМТ", "сколько мне нужно калорий в день", "какой у меня рост в профиле", "что у меня в профиле".

- `get_profile` returns `first_name`, `last_name`, `email`, `age`, `height` (cm), `weight` (kg, the latest weigh-in), `gender`, `language`, `activity_level`, and the goal fields while a goal is set. A value that is not filled in is `null`.
- `get_metrics` returns:
  - `bmi` and `bmi_category`: `severely_underweight`, `underweight`, `normal`, `overweight`, `obese_class_1`, `obese_class_2`, `obese_class_3`;
  - `bmr`: basal metabolic rate, kcal per day at rest; `tdee`: total daily energy expenditure, kcal per day with the `activity_level` of the profile (`sedentary`, `lightly_active`, `moderate`, `very_active`, `extra_active`);
  - `health_status`: `below_healthy_weight`, `healthy_weight`, `above_healthy_weight`, `significantly_above_healthy_weight`, or `incomplete_data`.
- A key that is absent was not calculated. `incomplete_data` means the BMI could not be calculated: it needs the height and at least one weigh-in. `bmr` and `tdee` also need the age and the gender. Call `get_profile` to see which of them is `null` and tell the user what to fill in: the weight with `add_weight`, everything else on the website.
- When the profile has no activity level (`activity_level` is `null` in `get_profile`), `tdee` is calculated for `sedentary` and `activity_level` shows `sedentary`: say that this is an assumption, not the user's choice, and that the activity level is set on the website. `activity_level_source` tells the two apart: `"profile"` is the level the user chose, `"default"` is the assumed `sedentary`.
- Translate the codes into the user's language; give the numbers as they are, without medical advice the user did not ask for.
- The name and the email are personal data: show them only when the user asks for them.
- **The skill cannot change the profile.** When the user asks to change the name, age, height, gender, activity level or language, say that this is done on the website, on the Profile page, and do not try another way. The weight in the profile is the latest weigh-in: change it with `add_weight` or `edit_weight`.

## Reports

Use `get_report` for questions about a period: "как менялся вес за месяц", "сколько калорий в среднем за неделю", "покажи март".

```
get_report {"from": "2026-03-01", "to": "2026-03-31"}
```

```json
{
  "weight_history": [{"date": "2026-03-02", "weight": 80.4}, {"date": "2026-03-09", "weight": 79.8}],
  "calorie_history": [{"date": "2026-03-01", "calories": 2140}, {"date": "2026-03-02", "calories": 1890}]
}
```

- Both lists have one row per day, sorted by date: the average weight of the day's weigh-ins and the calorie total of the day. A day without data has no row.
- Pass both `from` and `to`, or neither: without them the report covers the last 30 days. Always say in the reply which period you used.
- The server only lists the days. Averages, the change between the first and the last weigh-in, the best and the worst day are your arithmetic on these numbers: do what the user asked, and count an average only over the days that have a row, saying how many days that is.
- The report has calories only. For the food, macros and fibre of one day use `get_totals`, and for the weigh-ins with their IDs use `list_weights`.

## Error handling

A tool that fails answers with an error result whose text says what is wrong. Nothing was stored or changed unless the entry below says otherwise.

- `add_meal` answers with `existing_ingredient` and `item_index` → a new ingredient has the same name as an existing one (case, spacing and "ё/е" are ignored). Replace that item's `new_ingredient` with the `ingredient_id` and send the whole meal again. Nothing was saved.
- `add_ingredient` answers with `existing_ingredient` → the product is already in the list. Nothing was created. Tell the user its current values; if they differ from the label, offer to update it with `edit_ingredient` and do it only after the user agrees.
- `edit_ingredient` answers with `existing_ingredient` → another ingredient already has that name. Nothing was changed. Tell the user and ask whether to keep both under different names or to use the existing one; do not delete or merge anything on your own.
- `add_meal` rejects an item → the message names the item (`items[2]: …`) and the problem. Fix it and send the whole meal again. Nothing was saved.
- `edit_entry` or `edit_ingredient` rejects a value → the message names the field and the limit. Nothing was changed.
- `add_ingredient` rejects a value → the message names the field and the limit. Nothing was created.
- `Food entry not found` on `edit_entry` or `delete_entry` → there is no such entry (already deleted, or a wrong ID). Check with `list_entries`.
- `Ingredient not found` on `edit_ingredient` or `delete_ingredient` → there is no such ingredient (already deleted, a wrong ID, or an ID from another server). Fetch `list_ingredients` again.
- An error on `add_weight`, `edit_weight` or `set_goal` → the message says what is wrong: a missing argument (`add_weight` needs `weight` and `date`, `edit_weight` also the `id`), a weight outside 1–500 kg, a target weight outside 30–300 kg, `Target date must be in the future`, `Start date must not be in the future`, `Invalid goal parameters` (the start is on or after the deadline), `No weight data available` (record a weigh-in first). Nothing was changed.
- `Weight entry not found` on `edit_weight` or `delete_weight` → there is no such weigh-in (already deleted, a wrong ID, or an ID from another server). Check with `list_weights`.
- A date was not written as `YYYY-MM-DD` → the message names the argument. Nothing was done; fix the date and call the tool again.
- `list_entries`, `list_weights` or `get_report` answers that the result is too large → the message names the number of items found. Ask for a shorter date range (for `list_weights` with `all: true`, use `from` and `to`).
- The server rejects the connection as unauthorized (HTTP 401) → the API key of the connection was rejected. Do not retry. Ask the user to check the key of the connection in Kkal Tracker (Settings → AI and the API Keys tab); a claude.ai connector gets a new key only by being removed and added again.
- A rate limit error (HTTP 429) → wait a few seconds and retry once.
- A timeout, a network error or an internal error on `add_meal` → the meal may have been saved anyway. Call `list_entries` and look for it before sending it again; a blind retry is how a meal gets logged twice.
- A timeout, a network error or an internal error on `add_weight` → the weigh-in may have been stored anyway. Call `list_weights` with `from` and `to` both set to the day you passed in `date` and look for it before sending it again.
