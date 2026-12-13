New pages are written in SCP Markdown: ordinary Markdown with a few additions for the way Foundation documents are put together. Pages imported from the SCP Wiki keep their original HTML and are edited as HTML.

## Clearance levels and roles

Every account carries a clearance level. It decides what you can read and what you can change.

| Level | Designation | What it allows |
|---|---|---|
| 0 | Unrestricted | Reading public files (visitors without an account) |
| 1 | Confidential | Voting, drafting pages named `sandbox:…` |
| 2 | Restricted | Creating pages, editing your own |
| 3 | Secret | Editing any page, reverting revisions |
| 4 | Top Secret | Locking, hiding, renaming and deleting pages; managing personnel up to Level 3 |
| 5 | Thaumiel | The O5 Council: everything, including the command terminal |

The first account created on a fresh installation is seated on the O5 Council.

## The item header

Start an item file with a block of metadata between two `---` lines. It fills the classification header at the top of the page.

```
---
item: SCP-9213
class: Keter
secondary: Thaumiel
disruption: Keneq
risk: Danger
clearance: 4
---
```

Add `memetic: yes` to put the whole file behind a cognitohazard warning that readers must acknowledge.

## Redaction

Black bars and expunged markers are styled automatically: write `[REDACTED]`, `[DATA EXPUNGED]` or a run of block characters like `████`, and they render as [DATA EXPUNGED] and ████████.

## Restricted sections

A section can be limited to a clearance level. Readers below it see a redaction notice in its place; the text itself never reaches their browser, and it is left out of search.

```
:::clearance 4
Recovered footage shows the subject speaking for the first time.
:::
```

:::clearance 3
You are reading this because you hold Level 3 clearance or higher.
:::

For a single phrase, write `{{L4:the phrase}}`. Material for the O5 Council alone goes in an `:::o5` block.

Pages that contain restricted sections hide their source and history from readers who could not see every section.

## Memetic kill agents

```
:::memetic Visual kill agent
The real containment procedures follow.
:::
```

:::memetic Demonstration agent
Inoculation confirmed. This is the content behind the agent.
:::

The agent is drawn from the page's name, so each file has its own. It never flashes, and it holds still for readers who prefer reduced motion.

## Containers

Containers open with `:::name` and close with `:::` on a line of their own. They can be nested.

| Container | Use |
|---|---|
| `:::collapsible Label` | A fold the reader opens, for addenda and logs |
| `:::document Title` | A boxed document: interview logs, memos, letters |
| `:::notice` and `:::warning` | Notices at the head of a file |
| `:::tabs` holding `:::tab Name` blocks | Tabbed sections |
| `:::figure right 300` | An image with caption, floated left, right or centred, with a width |
| `:::div class-name` | A plain box with your own class, for page stylesheets |
| `:::center` and `:::right` | Alignment |

:::document Interview Log 9213-1
**Interviewer:** Dr. ███████

**Subject:** SCP-9213

**Dr. ███████:** Do you know why you are here?

**SCP-9213:** I know why *you* are.
:::

## Links

Link to another page with `[[scp-173]]` or `[[scp-173|the sculpture]]`. Links to pages that do not exist yet are marked so they can be written.

## Page stylesheets

Each page can carry its own CSS in the stylesheet field under the editor. It applies to that page alone: selectors are confined to the article, and `body`, `:root` and `#page-content` refer to the article itself, so stylesheets written for the SCP Wiki mostly work unchanged. Imported pages keep the CSS their authors wrote.

## Licence

Everything here is released under CC BY-SA 3.0, the licence of the SCP Wiki. Imported pages credit their original authors and link to their source.
