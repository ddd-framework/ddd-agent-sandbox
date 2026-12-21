---
decisionCriteria: "The user wants a PDF report or slides as PDF without PowerPoint."
shortDescription: "builds a PDF report or PDF slides with Typst"
isSubSkill: true
description: >-
  A PDF report or slides as PDF without PowerPoint, set with Typst (full image), from the installation's report
  template when it preloads one, with charts from matplotlib. Data, brand, check and hand-over come from
  Agent.Sandbox.Documents; a PowerPoint file: Agent.Sandbox.Pptx.
---
# PDF report (Typst)

Start from the kit's example report when `$SANDBOX_PRELOAD` has one, never from scratch:

1. Figures from the tool results into a script, never estimated.
2. Charts: a matplotlib script in your conversation folder (`work/conversation-<id>/`, the shell's start folder;
   written as `work/conversation/charts.py`) writes PNGs next to it.
3. Copy the example `.typ` to `report.typ` in that folder (or write a short one: title, key figures, chart, table,
   conclusion); every figure in the user's number format. Paths in the `.typ` are relative to its folder
   (`image("chart.png")`); a file elsewhere in the workspace starts with `/` from the root `/workspace`
   (`image("/.preload/<kit>/logo.png")`), so a copied example's relative paths to its kit change that way.
4. From the conversation folder: `typst compile --root /workspace report.typ /workspace/out/reports/<name>.pdf` (add
   `--font-path` of the kit's fonts when it has some; fonts of a mounted space: `drive pin <fonts folder>` first, or
   copy them to `fonts/` in the conversation folder, never a `--font-path` on a mount folder that is not pinned).
5. `pdfinfo` (a report: 2–4 pages) and `pdftotext`: every key figure is there; then the check of
   Agent.Sandbox.Documents.

- A missing input (a picture, a font, a data file) ends the build with an error, never a placeholder: the script
  checks every path it reads before it compiles (`test -f`, Python `Path.exists()`), and Typst fails on a missing
  `image(...)` — keep it that way, no fallback box. Check the result before you say done; when you are unsure it
  is right, ask `consultAdvisor` (rendered pages in `files`) if it is offered.

- Slides as PDF: a 16:9 page (`#set page(width: 33.867cm, height: 19.05cm)`), every first-level heading starts a
  slide. A chart on a slide gets a height (`image("…", height: 9cm)`), never `width: 100%`: a picture that does not fit
  moves to the next slide and leaves a nearly empty one.
- No Typst in the workspace ("command not found", base image): build the PDF with python-pptx and soffice, or with
  matplotlib's PdfPages for a chart report, and say so.
