---
name: frontend-style
description: Kkal Tracker frontend conventions - Tailwind page layouts, cards, headers, form inputs, CalculatorInput, buttons, i18n and units. Use when creating or changing pages and components in web/.
---

# Frontend Style Standards

Strict Tailwind CSS utility-first approach with standardized layout patterns. Reference pages: `DashboardPage.tsx`,
`FoodList.tsx`, `Profile.tsx`, `Report.tsx`.

## Critical rules
1. **Never use undefined CSS classes**: semantic classes like `.page`, `.card`, `.page-header` were removed during the
   Tailwind migration
2. **Only Tailwind utilities** for styling
3. **Follow existing patterns** of the reference pages
4. **Responsive**: always include breakpoints (`md:`, `lg:`) for padding and layout
5. **Consistency over customization**: standard patterns rather than a unique layout per page
6. **Every user-facing string** through `t('key')` (`useTranslation()`), added to all 4 locale files in
   `web/src/i18n/locales/` (`en_US`, `uk_UA`, `ru_UA`, `bg_BG`). Units too: `common.kg`, `common.g`,
   `common.kcalPerDay`, `common.kcalPer100g` — no Latin "kg"/"kcal" in non-Latin locales
7. Functional components with hooks, TanStack Query for server state, TanStack Router for routing, `lucide-react` icons

## API calls
Every request to an authenticated route goes through `apiFetch` of `web/src/api/client.ts` (same arguments and
`Response` as `fetch`, so the service keeps its own error handling). It adds the Bearer token, which lives only in
that module, and renews it on a 401 with one repeat of the request: never read or store a token, never build an
`Authorization` header, never put a token into `sessionStorage` / `localStorage`. Pass a body that can be sent
twice (a string). Only the public routes (`languages`, register, activation) use `fetch` directly. Session details:
"Sessions" in `docs/architecture.md`.
```ts
import { apiFetch } from './client';

const response = await apiFetch('/api/weight', {
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify(data),
});
if (!response.ok) throw new Error('Failed to create weight entry');
```

## Page layout
Standard content pages (Dashboard, Food List, Profile, ...) — constrained width:
```tsx
<div className="max-w-screen-xl mx-auto px-4 py-2 md:px-6 lg:px-8">
```
Data visualization pages (Reports, charts) — full width, same padding:
```tsx
<div className="px-4 py-2 md:px-6 lg:px-8">
```

## Card / section
```tsx
<div className="bg-white rounded-lg shadow-md p-4">
```

## Page header
```tsx
<div className="mb-6">
  <h2 className="text-3xl font-semibold text-gray-800">{t('page.title')}</h2>
</div>
```

## Form inputs
```tsx
<input
  type="text"
  className="w-full px-3 py-2 border border-gray-300 rounded-md focus:outline-none focus:ring-2 focus:ring-blue-500 disabled:bg-gray-100 disabled:text-gray-500"
/>
```
Numeric inputs (weight, calories, fats, carbs, proteins, fibre) use the integrated calculator:
```tsx
import CalculatorInput from '@/components/CalculatorInput';

<CalculatorInput
  id="weight"
  value={weight}
  onChange={setWeight}
  className="w-full px-3 py-2 border border-gray-300 rounded-md focus:outline-none focus:ring-2 focus:ring-blue-500"
  required
/>
```
The calculator icon on the right toggles a keypad below the input; the input itself is the display. Supports keyboard
and buttons, `+ - * / ( )`, evaluates on `=`, Enter or blur, `C` clears, `←` deletes. Focus stays on the input. Used
in AddFoodEntryForm, EditEntryModal, AddIngredientModal, EditIngredientModal.

## Buttons
Primary:
```tsx
<button className="px-6 py-2 bg-blue-500 text-white rounded-md hover:bg-blue-600 disabled:bg-gray-400 disabled:cursor-not-allowed transition-colors">
```
Secondary / outline:
```tsx
<button className="px-4 py-2 border border-gray-300 rounded-md hover:bg-gray-50 transition-colors">
```

## Copyable values
A read-only value the user copies (URL, key, command): a `code` box that wraps inside itself plus an icon button,
with the copy feedback of the API Keys tab (`Check` icon and `settings.apiKeys.created.copied` for 2 s). The
accessible name goes on the wrapper (`role="group"`): a `code` element does not take one. The status element is
always rendered and filled when copied, otherwise it is not announced reliably. Reference: `CopyBox` in
`components/settings/McpConnectBlock.tsx`.
```tsx
<div role="group" aria-label={label}>
  <div className="flex items-start gap-2">
    <code className="flex-1 min-w-0 px-3 py-2 text-sm font-mono break-all bg-gray-50 border border-gray-200 rounded-md text-gray-800">
      {value}
    </code>
    <button
      type="button"
      aria-label={`${t('settings.apiKeys.created.copy')}: ${label}`}
      className="flex-shrink-0 p-2 text-gray-500 hover:text-blue-600 disabled:text-gray-300 disabled:cursor-not-allowed transition-colors"
    >
      {copied ? <Check size={18} className="text-green-600" /> : <Copy size={18} />}
    </button>
  </div>
  <p role="status" className={copied ? 'mt-1 text-sm text-green-600' : 'sr-only'}>
    {copied ? t('settings.apiKeys.created.copied') : ''}
  </p>
</div>
```

## Theme pitfalls
- `max-w-sm`, `max-w-md`, `max-w-2xl` (any size the theme also defines as `--spacing-*` in `styles/tailwind.css`)
  resolve to the spacing value (0.5rem, 0.75rem, 2rem), not to a container width: a card with `max-w-sm` collapses.
  Use a fixed width such as `w-80` (the login card) plus `max-w-full`
- `styles/global.css` sets `font-size` on `h1`–`h6` outside the Tailwind layers, so a `text-*` utility on a heading
  has no effect

## List markers (temporary workaround)
`web/src/styles/global.css` has `li { list-style: none }` outside the Tailwind layers, so `list-decimal` /
`list-disc` on an `ol` / `ul` shows no markers anywhere. This is a known defect with a follow-up task: remove that
rule (Tailwind's preflight already resets the lists). **Until then, and only where the markers are essential**
(numbered steps), an important utility on the items is the workaround:
```tsx
<ol className="ml-5 space-y-3 text-sm text-gray-700 [&>li]:list-decimal!">
```
It is not a pattern to spread: when the rule is removed, replace it with plain `list-decimal` on the `ol` (used in
`McpConnectBlock.tsx`) and delete this section.

## Replacing old CSS classes
| Old class | Replacement |
|-----------|-------------|
| `.page` | `max-w-screen-xl mx-auto px-4 py-2 md:px-6 lg:px-8` (or the full-width variant) |
| `.card` | `bg-white rounded-lg shadow-md` |
| `.page-header` | `mb-6` |
| `.page-title` | `text-3xl font-semibold text-gray-800` |
