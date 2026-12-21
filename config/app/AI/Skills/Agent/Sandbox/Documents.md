---
decisionCriteria: "The user wants a document for people built in the workspace: a presentation, a PDF report, an Excel workbook or a chart."
shortDescription: "builds presentations, PDF reports, Excel workbooks and charts for people, checked page by page"
isSubSkill: true
subSkillNames: [Agent.Sandbox.Pptx, Agent.Sandbox.Pdf, Agent.Sandbox.Excel]
turnMinimumSteps: 30
description: >-
  Documents for people built in the workspace: a presentation (slides, deck, pptx), a PDF report, an Excel workbook
  or a chart image. Holds the data rules, number and language rules, the brand kit of the installation when it has
  one, the visual check of all pages and the hand-over; its block lists the format skills (Agent.Sandbox.Pptx,
  Agent.Sandbox.Pdf, Agent.Sandbox.Excel). Load it with the format skill before writing the script.
---
# Documents for people

Load the format skill of the document in the same `load_skills` call. A document from several sources (data,
charts, build, check, save): first plan the steps (data · script with charts · build · render and look · save).

Data

- Every figure from a tool result or a file: write the rows into the script as data, never estimate.
- Leave test, template and demo rows out of an overview and say which; an item the user names is always in.
- The user's language and number format (decimal and thousands separators, dates); big figures rounded (7.6 M);
  percent as the user writes it.
- Source line: the system and the date, never tool names.
- Titles carry the statement ("North leads with 412 km"), not only the topic.

Brand kit

- The installation may preload a kit below `$SANDBOX_PRELOAD` (fonts, colours, logo, a Python module, Typst
  templates): `ls $SANDBOX_PRELOAD` and read its README before the first script; use its functions instead of your
  own styling. Do not read the kit's source; `help(<module>.<function>)` for one function.
- Without a kit: one clear sans-serif font (DejaVu Sans, Liberation Sans), one accent colour, plenty of white space.
- Charts: matplotlib with the kit's style or a plain one, `savefig(…, dpi=200, bbox_inches="tight")`, axis labels in
  the user's language and number format.
- Logos: never recoloured or distorted; preparing one (SVG to PNG, trim, transparent background, scale): the Logos part of Agent.Sandbox.Shell.

Pictures made for the document (a picture set)

- When the order asks for pictures, illustrations, photos or images (cards, a deck, a report with pictures), they are
  generated pictures: load Agent.ImageGeneration and make them with `generateImageSet`. Shapes, icons or clip art
  drawn in the script (reportlab, matplotlib, SVG) are no pictures; a document without the generated pictures it was
  asked for is not done.
- ONE first step: the plan and every picture's description (label + what only it shows). Then, in ONE step, start the
  set (ONE `generateImageSet` call) AND the document: write the build script while the set is painted. Never wait
  idle for the pictures, never poll for them.
- The file names are known before the pictures exist: `<date> <label>.png` (today's date, the item's label) in the
  images folder the set's result names, below `/workspace`; the script refers to those paths and STOPS with an error
  that names every missing picture — never a placeholder, a grey box or an empty frame in its place. A picture that
  failed is made again (or named to the user as missing) before the build runs once more.
- Build in your conversation folder (`work/conversation-<id>/`, the shell's start folder; `writeWorkspaceFile` names
  a script there `work/conversation/<name>`, no id needed); only the finished PDF (or deck) goes to `/workspace/out/`.
- A picture goes into the document downscaled to its printed size (about 300 dpi: a 4 cm tile needs about 470 px; a
  photo as JPEG), never the generated PNG at full size; the build script downscales (Pillow), no step of its own. A
  PDF of a few pages above about 10 MB shows that mistake: shrink the pictures and build again. A file above the
  drive's scan limit stays locked and the owner never sees it (the save says `locked:`).
- After the set's end: only compile, look once (the check below), answer.

Files

- Results under a speaking folder (`out/decks/orders-2026.pptx`). Never overwrite a result of another conversation:
  a new name or a dated folder.

Check before handing over (once)

1. pptx/xlsx (full image), from the conversation folder: a pptx gets its PDF twin next to it
   (`soffice --headless --convert-to pdf --outdir /workspace/out/<folder> /workspace/out/<folder>/<name>.pptx`), an
   xlsx a check PDF here (`--outdir .`); then render the pages into the conversation folder
   (`pdftoppm -r 50 -png <the pdf> page`) and, for many pages, combine them into overview pictures of 6 pages each
   (Pillow).
2. ONE `viewWorkspaceImages` call with the pictures (up to 4; the real folder name,
   `work/conversation-<id>/page-1.png`). Right after it write one short line per page in your
   answer text ("p.3: table ok; p.6: nearly empty → fix"): overlapping or cut text, a nearly empty page, a missing
   chart or conclusion, a placeholder or grey box where a picture belongs, drawn shapes instead of the generated
   pictures the order asked for, fewer items than asked for. Any of them means the document is not done.
3. Fix in the script, rebuild, look at the overview once more. A single page large only on suspicion
   (`pdftoppm -r 80 -f n -l n -png`). Never view the same pictures twice.

Show early: when a tool that shows files to the user is loaded (a file widget), show the files right after the first
build, before the check; a fix rebuilds the same paths, so the widget stays current, and the user has the result even if
the turn ends early. Show only results (the document in `out/`); the check renders stay in your conversation folder
and are looked at with `viewWorkspaceImages`, never shown in a file widget, and a shown file is never deleted
afterwards.

Hand over: name every file made (pptx and its pdf) with its path, then a short answer with the key figures and the
hints.
