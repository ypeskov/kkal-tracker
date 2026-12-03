#!/usr/bin/env python3
"""Command-line client for the Kkal Tracker API: food diary, weight, weight goal, profile, health metrics and
reports (standard library only).

Commands:
  ingredients              list the user's ingredients (compact table, most used first)
  add                      store one meal; the meal JSON comes from --json or stdin
  entries [--from --to]    list diary entries with their IDs (default: today, UTC)
  totals --day YYYY-MM-DD  calories, fats, carbs, proteins and fiber of a meal (--meal IDs) and of the whole diary day
  edit ENTRY_ID [...]      change the weight, ingredient, calories, macros, fiber or time of a diary entry
  delete ENTRY_ID          delete a diary entry
  add-ingredient --name --kcal  add an ingredient to the list without logging it
  edit-ingredient ID [...] correct the name, calories, macros or fiber of an ingredient in the list
  delete-ingredient ID     delete an ingredient from the list (diary entries stay)
  weights [--from --to | --all]  list weigh-ins with their IDs (default: the last 30 days, UTC)
  add-weight --weight KG --date YYYY-MM-DD  record a weigh-in on the user's local day (both are required)
  edit-weight ID --weight KG --date YYYY-MM-DD  replace the weight and the day of a weigh-in (both are required)
  delete-weight ID         delete a weigh-in
  goal                     progress of the weight goal; null when no goal is set
  set-goal --target-weight KG (--target-date YYYY-MM-DD | --no-target-date) [--start-date YYYY-MM-DD]
                           set or change the weight goal (the deadline is replaced on every call)
  clear-goal               remove the weight goal
  profile                  show the profile (read-only: the profile is changed on the website)
  metrics                  health metrics: BMI, BMR, TDEE
  report [--from --to]     weight and calories per day (default: the last 30 days), sorted by date
  version                  print the version of this skill (no request)

Every command prints the HTTP status on failure and exits with code 1.
"""

import argparse
import datetime
import decimal
import json
import os
import sys
import urllib.error
import urllib.parse
import urllib.request

# --- Configuration -----------------------------------------------------------
# The skill downloaded from Kkal Tracker (Settings -> AI -> Download skill) is ready to use: the download puts
# the server address and a new API key of the user into the two lines below. If the key is not configured,
# download the skill again and install it in place of this one.
# For manual checks the environment variables KKAL_API_KEY and KKAL_BASE_URL override these values.
DEFAULT_BASE_URL = "https://kcal.peskov.info"
API_KEY = "API_KEY_HERE"
# -----------------------------------------------------------------------------

# The version of the whole skill (SKILL.md and this client): the date of the last change of either file.
# Bump it in every change of the skill template.
SKILL_VERSION = "2026-12-03"

# Assembled from parts: the download replaces the only literal placeholder, the one in the line above
API_KEY_PLACEHOLDER = "API_KEY_" + "HERE"
TIMEOUT_SECONDS = 30
NUTRIENTS = ("fats", "carbs", "proteins")
# Dietary fibre is summed and passed like a macro, but an entry without it is reported separately (without_fiber)
FIBER = "fiber"
GRAM_FIELDS = NUTRIENTS + (FIBER,)


def load_key():
    """The KKAL_API_KEY environment variable, then the constant above."""
    return os.environ.get("KKAL_API_KEY", "").strip() or API_KEY


BASE_URL = os.environ.get("KKAL_BASE_URL", DEFAULT_BASE_URL).rstrip("/")
API_KEY = load_key()


def fail(message):
    print(message, file=sys.stderr)
    sys.exit(1)


def request(method, path, body=None):
    """Send a request and return (status, parsed JSON or None)."""
    if not API_KEY or API_KEY == API_KEY_PLACEHOLDER:
        fail("API key is not configured. Download the skill again in Kkal Tracker (Settings -> AI -> "
             "Download skill) and install it in place of this one.")

    headers = {"X-API-Key": API_KEY, "Accept": "application/json"}
    data = None
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        headers["Content-Type"] = "application/json"

    req = urllib.request.Request(BASE_URL + "/api/v1" + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=TIMEOUT_SECONDS) as response:
            raw = response.read()
            try:
                return response.status, json.loads(raw) if raw else None
            except ValueError:
                # An older server answers unknown API calls with the website page instead of an error
                fail(f"HTTP {response.status}, but the answer is not JSON: the server does not support "
                     f"{method} /api/v1{path.split('?')[0]} (probably an older server version). Nothing was changed.")
    except urllib.error.HTTPError as error:
        raw = error.read()
        try:
            payload = json.loads(raw)
        except ValueError:
            payload = {"message": raw.decode("utf-8", "replace")}
        return error.code, payload
    except (urllib.error.URLError, TimeoutError) as error:
        # The request may or may not have reached the server: the caller must check before retrying
        fail(f"NETWORK ERROR: {error}. For 'add', run 'entries' to see whether the meal was stored before retrying. "
             "For 'add-weight', run 'weights' to see whether the weigh-in was stored before retrying.")


def print_json(payload):
    print(json.dumps(payload, ensure_ascii=False, indent=2))


def expect(status, payload, ok_status):
    if status != ok_status:
        print(f"HTTP {status}", file=sys.stderr)
        if payload is not None:
            print_json(payload)
        sys.exit(1)


def number(value):
    """Format a number without a trailing .0; missing values become '-'."""
    if value is None:
        return "-"
    return f"{value:g}"


def expect_supported(status, payload, ok_status, what, outcome="changed", not_found=None):
    """Like expect, but a 404 or 405 means an older server without the route.

    not_found is the message a current server answers for a missing object: that 404 is a normal error.
    """
    missing = not_found is not None and isinstance(payload, dict) and payload.get("message") == not_found
    if status in (404, 405) and not missing:
        fail(f"HTTP {status}: the server probably does not support {what} yet "
             f"(an older server version). Nothing was {outcome}.")
    expect(status, payload, ok_status)


def expect_ingredient_change(status, payload, ok_status, action="editing or deleting", outcome="changed"):
    """Like expect, but tells a missing ingredient from an older server without the ingredient routes."""
    expect_supported(status, payload, ok_status, f"{action} ingredients", outcome, not_found="Ingredient not found")


def check_date(option, value, hint=""):
    """Stop without a request unless value is a calendar date written as YYYY-MM-DD; None passes."""
    if value is None:
        return
    try:
        valid = len(value) == 10 and datetime.datetime.strptime(value, "%Y-%m-%d").date().isoformat() == value
    except ValueError:
        valid = False
    if not valid:
        fail(f"Invalid {option} {value!r}: expected a date as YYYY-MM-DD{hint}")


def cmd_ingredients(args):
    status, payload = request("GET", "/ingredients")
    expect(status, payload, 200)
    if args.json:
        print_json(payload)
        return

    ingredients = sorted(payload["ingredients"], key=lambda i: (-i["times_used"], i["name"].lower()))
    print("id\tname\tkcal_per_100g\tfats\tcarbs\tproteins\tfiber\ttimes_used\tlast_used")
    for i in ingredients:
        print("\t".join([
            str(i["id"]), i["name"], number(i["kcal_per_100g"]),
            number(i.get("fats")), number(i.get("carbs")), number(i.get("proteins")), number(i.get(FIBER)),
            str(i["times_used"]), i.get("last_used") or "-",
        ]))


def cmd_add(args):
    raw = args.json if args.json is not None else sys.stdin.read()
    try:
        meal = json.loads(raw)
    except ValueError as error:
        fail(f"The meal is not valid JSON: {error}")

    status, payload = request("POST", "/food", meal)
    expect(status, payload, 201)
    print_json(payload)


def cmd_entries(args):
    today = datetime.datetime.now(datetime.timezone.utc).date().isoformat()
    query = urllib.parse.urlencode({"type": "food", "from": args.date_from or today, "to": args.date_to or args.date_from or today})
    status, payload = request("GET", "/data?" + query)
    expect(status, payload, 200)
    print_json(payload.get("food", []))


def grams(value):
    """Round grams to a whole number, halves up (Python's round() would round 12.5 down to 12)."""
    return int(value.quantize(decimal.Decimal(1), rounding=decimal.ROUND_HALF_UP))


def totals_row(entries):
    """Calories (the server's entry calories) and grams of fats, carbs, proteins and fiber of the entries, unrounded."""
    row = {"kcal": sum(entry["calories"] for entry in entries)}
    for nutrient in GRAM_FIELDS:
        # Decimal from the shortest text form of each number: no binary float error before the halves-up rounding
        row[nutrient] = sum((decimal.Decimal(str(entry.get(nutrient) or 0)) * decimal.Decimal(str(entry["weight"]))
                             / 100 for entry in entries), decimal.Decimal(0))
    return row


def rounded(row):
    return {field: grams(value) if field in GRAM_FIELDS else value for field, value in row.items()}


def cmd_totals(args):
    day = args.day
    check_date("--day", day, hint=", e.g. the 'day' of the add or edit response")
    if args.expect_meal_kcal is not None and not args.meal:
        fail("--expect-meal-kcal needs the entry IDs of the meal in --meal")

    query = urllib.parse.urlencode({"type": "food", "from": day, "to": day})
    status, payload = request("GET", "/data?" + query)
    expect(status, payload, 200)
    entries = (payload or {}).get("food") or []

    meal_ids = list(dict.fromkeys(args.meal or []))
    found_ids = {entry["id"] for entry in entries}
    meal = None
    if args.meal:
        meal_entries = [entry for entry in entries if entry["id"] in meal_ids]
        meal = {"entry_ids": [entry_id for entry_id in meal_ids if entry_id in found_ids]}
        meal.update(rounded(totals_row(meal_entries)))
    day_total = {"entries": len(entries)}
    day_total.update(rounded(totals_row(entries)))
    missing_meal_ids = [entry_id for entry_id in meal_ids if entry_id not in found_ids]

    check = {"meal": None, "day": None}
    if args.expect_meal_kcal is not None:
        meal_ok = meal["kcal"] == args.expect_meal_kcal and not missing_meal_ids
        check["meal"] = "ok" if meal_ok else "mismatch"
    if args.expect_day_kcal is not None:
        check["day"] = "ok" if day_total["kcal"] == args.expect_day_kcal else "mismatch"

    print_json({
        "day": day,
        "meal": meal,
        "day_total": day_total,
        "missing_meal_ids": missing_meal_ids,
        "without_macros": [
            {"id": entry["id"], "food": entry["food"], "in_meal": entry["id"] in meal_ids}
            for entry in entries if all(entry.get(nutrient) is None for nutrient in NUTRIENTS)
        ],
        # Fibre 0 is a known value: only the entries without any fibre value understate the fibre totals
        "without_fiber": [
            {"id": entry["id"], "food": entry["food"], "in_meal": entry["id"] in meal_ids}
            for entry in entries if entry.get(FIBER) is None
        ],
        "check": check,
    })


def cmd_edit(args):
    changes = {
        "weight": args.weight,
        "ingredient_id": args.ingredient_id,
        "kcal_per_100g": args.kcal,
        "fats": args.fats,
        "carbs": args.carbs,
        "proteins": args.proteins,
        "fiber": args.fiber,
        "meal_datetime": args.datetime,
    }
    changes = {field: value for field, value in changes.items() if value is not None}
    if not changes:
        fail("Nothing to change: pass --weight, --ingredient-id, --kcal, --fats, --carbs, --proteins, --fiber or --datetime")

    status, payload = request("PUT", f"/food/{args.entry_id}", changes)
    expect(status, payload, 200)
    print_json(payload)


def cmd_delete(args):
    status, payload = request("DELETE", f"/food/{args.entry_id}")
    expect(status, payload, 204)
    print(f"Entry {args.entry_id} deleted")


def cmd_add_ingredient(args):
    ingredient = {"name": args.name, "kcal_per_100g": args.kcal}
    # 0 is a value and is sent; only the macros and the fiber that were not passed stay unknown
    ingredient.update({nutrient: getattr(args, nutrient) for nutrient in GRAM_FIELDS
                       if getattr(args, nutrient) is not None})

    status, payload = request("POST", "/ingredients", ingredient)
    # POST never answers "Ingredient not found": a 404 or 405 is always an older server without the route
    expect_ingredient_change(status, payload, 201, action="adding", outcome="created")
    print_json(payload)


def cmd_edit_ingredient(args):
    changes = {
        "name": args.name,
        "kcal_per_100g": args.kcal,
        "fats": args.fats,
        "carbs": args.carbs,
        "proteins": args.proteins,
        "fiber": args.fiber,
    }
    changes = {field: value for field, value in changes.items() if value is not None}
    if not changes:
        fail("Nothing to change: pass --name, --kcal, --fats, --carbs, --proteins or --fiber")

    status, payload = request("PUT", f"/ingredients/{args.ingredient_id}", changes)
    expect_ingredient_change(status, payload, 200)
    print_json(payload)


def cmd_delete_ingredient(args):
    status, payload = request("DELETE", f"/ingredients/{args.ingredient_id}")
    expect_ingredient_change(status, payload, 204)
    print(f"Ingredient {args.ingredient_id} deleted")


WEIGHT_NOT_FOUND = "Weight entry not found"
DEFAULT_WEIGHTS_DAYS = 30


def cmd_weights(args):
    check_date("--from", args.date_from)
    check_date("--to", args.date_to)
    if args.all and (args.date_from or args.date_to):
        fail("--all lists the whole history: do not combine it with --from or --to")

    path = "/weight"
    if not args.all:
        date_to = args.date_to or datetime.datetime.now(datetime.timezone.utc).date().isoformat()
        date_from = args.date_from or (datetime.date.fromisoformat(date_to)
                                       - datetime.timedelta(days=DEFAULT_WEIGHTS_DAYS)).isoformat()
        path += "?" + urllib.parse.urlencode({"from": date_from, "to": date_to})
    status, payload = request("GET", path)
    expect_supported(status, payload, 200, "weights")
    # The server answers an empty history with null
    print_json(payload or [])


def cmd_add_weight(args):
    check_date("--date", args.date)
    # The day is always sent: without it the server stores the current time and files the entry under the UTC day,
    # which is the wrong day for a user east of UTC in the early morning
    status, payload = request("POST", "/weight", {"weight": args.weight, "recorded_at": args.date})
    expect_supported(status, payload, 201, "add-weight")
    print_json(payload)


def cmd_edit_weight(args):
    check_date("--date", args.date)
    # The route replaces both values: without the date the server would move the entry to the current time
    status, payload = request("PUT", f"/weight/{args.weight_id}", {"weight": args.weight, "recorded_at": args.date})
    expect_supported(status, payload, 200, "edit-weight", not_found=WEIGHT_NOT_FOUND)
    print_json(payload)


def cmd_delete_weight(args):
    status, payload = request("DELETE", f"/weight/{args.weight_id}")
    expect_supported(status, payload, 204, "delete-weight", not_found=WEIGHT_NOT_FOUND)
    print(f"Weight entry {args.weight_id} deleted")


def cmd_goal(args):
    status, payload = request("GET", "/profile/goal")
    expect_supported(status, payload, 200, "goal")
    # null: no goal is set
    print_json(payload)


def cmd_set_goal(args):
    check_date("--target-date", args.target_date)
    check_date("--start-date", args.start_date)
    # The route replaces the deadline: it is sent again or left out on purpose (--no-target-date), never forgotten
    body = {"target_weight": args.target_weight}
    if args.target_date is not None:
        body["target_date"] = args.target_date
    if args.start_date is not None:
        body["start_date"] = args.start_date

    status, payload = request("PUT", "/profile/goal", body)
    expect_supported(status, payload, 200, "set-goal")
    print_json(payload)


def cmd_clear_goal(args):
    status, payload = request("DELETE", "/profile/goal")
    expect_supported(status, payload, 204, "clear-goal")
    print("Weight goal cleared")


def cmd_profile(args):
    status, payload = request("GET", "/profile")
    expect_supported(status, payload, 200, "profile")
    print_json(payload)


def cmd_metrics(args):
    status, payload = request("GET", "/metrics")
    expect_supported(status, payload, 200, "metrics")
    print_json(payload)


def cmd_report(args):
    check_date("--from", args.date_from)
    check_date("--to", args.date_to)
    if (args.date_from is None) != (args.date_to is None):
        fail("report needs both --from and --to, or neither (the last 30 days): the server ignores a single date")

    path = "/reports/data"
    if args.date_from is not None:
        path += "?" + urllib.parse.urlencode({"from": args.date_from, "to": args.date_to})
    status, payload = request("GET", path)
    expect_supported(status, payload, 200, "report")
    # The server lists the days in no particular order
    print_json({name: sorted((payload or {}).get(name) or [], key=lambda row: row["date"])
                for name in ("weight_history", "calorie_history")})


def cmd_version(args):
    print(SKILL_VERSION)


def main():
    parser = argparse.ArgumentParser(description="Kkal Tracker API client")
    commands = parser.add_subparsers(dest="command", required=True)

    ingredients = commands.add_parser("ingredients", help="list ingredients")
    ingredients.add_argument("--json", action="store_true", help="print the raw JSON response")
    ingredients.set_defaults(func=cmd_ingredients)

    add = commands.add_parser("add", help="store one meal")
    add.add_argument("--json", help="meal as a JSON string (read from stdin when omitted)")
    add.set_defaults(func=cmd_add)

    entries = commands.add_parser("entries", help="list diary entries with IDs")
    entries.add_argument("--from", dest="date_from", help="YYYY-MM-DD (default: today, UTC)")
    entries.add_argument("--to", dest="date_to", help="YYYY-MM-DD (default: same as --from)")
    entries.set_defaults(func=cmd_entries)

    totals = commands.add_parser(
        "totals", help="calories and grams of fats, carbs, proteins and fiber of a meal and of the whole diary day")
    totals.add_argument("--day", required=True, metavar="YYYY-MM-DD",
                        help="the diary day, YYYY-MM-DD: the 'day' of the add or edit response (UTC)")
    totals.add_argument("--meal", type=int, nargs="+", action="extend", metavar="ID",
                        help="entry IDs of the meal just stored; without it the meal row is null")
    totals.add_argument("--expect-meal-kcal", type=int, metavar="N",
                        help="total_calories of the add response: check.meal is ok when the meal adds up to it")
    totals.add_argument("--expect-day-kcal", type=int, metavar="N",
                        help="day_total_calories of the add or edit response: check.day is ok when the day adds up to it")
    totals.set_defaults(func=cmd_totals)

    edit = commands.add_parser("edit", help="change a diary entry; options that are not passed keep their values")
    edit.add_argument("entry_id", type=int)
    edit.add_argument("--weight", type=float, help="new weight in grams")
    edit.add_argument("--ingredient-id", type=int, help="switch the entry to another existing ingredient")
    edit.add_argument("--kcal", type=float, help="calories per 100 g for this entry only")
    edit.add_argument("--fats", type=float, help="fats, grams per 100 g, for this entry only")
    edit.add_argument("--carbs", type=float, help="carbohydrates, grams per 100 g, for this entry only")
    edit.add_argument("--proteins", type=float, help="proteins, grams per 100 g, for this entry only")
    edit.add_argument("--fiber", type=float, help="dietary fiber, grams per 100 g, for this entry only")
    edit.add_argument("--datetime", help="new meal time, RFC 3339 with the UTC offset")
    edit.set_defaults(func=cmd_edit)

    delete = commands.add_parser("delete", help="delete a diary entry")
    delete.add_argument("entry_id", type=int)
    delete.set_defaults(func=cmd_delete)

    add_ingredient = commands.add_parser(
        "add-ingredient", help="add an ingredient to the list without logging anything to the diary")
    add_ingredient.add_argument("--name", required=True, help="name of the product, short, in the user's language")
    add_ingredient.add_argument("--kcal", type=float, required=True, help="calories per 100 g")
    add_ingredient.add_argument("--fats", type=float, help="fats, grams per 100 g")
    add_ingredient.add_argument("--carbs", type=float, help="carbohydrates, grams per 100 g")
    add_ingredient.add_argument("--proteins", type=float, help="proteins, grams per 100 g")
    add_ingredient.add_argument("--fiber", type=float, help="dietary fiber, grams per 100 g (0 is a value)")
    add_ingredient.set_defaults(func=cmd_add_ingredient)

    edit_ingredient = commands.add_parser(
        "edit-ingredient",
        help="correct an ingredient of the list for all future entries; logged entries do not change")
    edit_ingredient.add_argument("ingredient_id", type=int)
    edit_ingredient.add_argument("--name", help="new name")
    edit_ingredient.add_argument("--kcal", type=float,
                                 help="calories per 100 g of the ingredient, for all future entries "
                                      "(unlike 'edit --kcal', which changes one entry only)")
    edit_ingredient.add_argument("--fats", type=float, help="fats, grams per 100 g")
    edit_ingredient.add_argument("--carbs", type=float, help="carbohydrates, grams per 100 g")
    edit_ingredient.add_argument("--proteins", type=float, help="proteins, grams per 100 g")
    edit_ingredient.add_argument("--fiber", type=float, help="dietary fiber, grams per 100 g (0 is a value)")
    edit_ingredient.set_defaults(func=cmd_edit_ingredient)

    delete_ingredient = commands.add_parser(
        "delete-ingredient", help="delete an ingredient from the list; logged entries stay, no undo")
    delete_ingredient.add_argument("ingredient_id", type=int)
    delete_ingredient.set_defaults(func=cmd_delete_ingredient)

    weights = commands.add_parser("weights", help="list weigh-ins with IDs, oldest first (--all: newest first)")
    weights.add_argument("--from", dest="date_from", metavar="YYYY-MM-DD", help="default: 30 days before --to")
    weights.add_argument("--to", dest="date_to", metavar="YYYY-MM-DD", help="default: today, UTC")
    weights.add_argument("--all", action="store_true", help="the whole history, without dates")
    weights.set_defaults(func=cmd_weights)

    add_weight = commands.add_parser(
        "add-weight", help="record a weigh-in; --date is the user's local calendar day and is required")
    add_weight.add_argument("--weight", type=float, required=True, metavar="KG", help="weight in kg")
    add_weight.add_argument("--date", required=True, metavar="YYYY-MM-DD",
                            help="day of the weigh-in in the user's time zone (today unless the user names another day)")
    add_weight.set_defaults(func=cmd_add_weight)

    edit_weight = commands.add_parser(
        "edit-weight", help="replace the weight and the day of a weigh-in; both are required, "
                            "take the one that does not change from 'weights'")
    edit_weight.add_argument("weight_id", type=int, metavar="ID")
    edit_weight.add_argument("--weight", type=float, required=True, metavar="KG", help="weight in kg")
    edit_weight.add_argument("--date", required=True, metavar="YYYY-MM-DD", help="day of the weigh-in")
    edit_weight.set_defaults(func=cmd_edit_weight)

    delete_weight = commands.add_parser("delete-weight", help="delete a weigh-in")
    delete_weight.add_argument("weight_id", type=int, metavar="ID")
    delete_weight.set_defaults(func=cmd_delete_weight)

    goal = commands.add_parser("goal", help="progress of the weight goal; prints null when no goal is set")
    goal.set_defaults(func=cmd_goal)

    set_goal = commands.add_parser(
        "set-goal", help="set or change the weight goal; the deadline is replaced, so one of --target-date and "
                         "--no-target-date is required")
    set_goal.add_argument("--target-weight", type=float, required=True, metavar="KG", help="target weight in kg")
    deadline = set_goal.add_mutually_exclusive_group(required=True)
    deadline.add_argument("--target-date", metavar="YYYY-MM-DD", help="the deadline of the goal")
    deadline.add_argument("--no-target-date", action="store_true",
                          help="a goal without a deadline; removes the deadline of an existing goal")
    set_goal.add_argument("--start-date", metavar="YYYY-MM-DD",
                          help="move the start of the goal to this day (default: an existing goal keeps its start)")
    set_goal.set_defaults(func=cmd_set_goal)

    clear_goal = commands.add_parser("clear-goal", help="remove the weight goal")
    clear_goal.set_defaults(func=cmd_clear_goal)

    profile = commands.add_parser("profile", help="show the profile; it cannot be changed with this client")
    profile.set_defaults(func=cmd_profile)

    metrics = commands.add_parser("metrics", help="health metrics: BMI, BMR, TDEE")
    metrics.set_defaults(func=cmd_metrics)

    report = commands.add_parser("report", help="average weight and calorie total per day, sorted by date")
    report.add_argument("--from", dest="date_from", metavar="YYYY-MM-DD", help="needs --to (default: the last 30 days)")
    report.add_argument("--to", dest="date_to", metavar="YYYY-MM-DD", help="needs --from")
    report.set_defaults(func=cmd_report)

    version = commands.add_parser("version", help="print the version of this skill; sends no request")
    version.set_defaults(func=cmd_version)

    args = parser.parse_args()
    args.func(args)


if __name__ == "__main__":
    main()
