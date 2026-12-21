---
requiredAccountRights: ['useSandbox']
decisionCriteria: "The user wants a file made, read or changed (Excel, Word, PDF, a presentation, CSV, a script), a calculation or analysis over data, or asks what is in the workspace."
shortDescription: "works in the persistent workspace like on a computer: files, documents, calculations, scripts"
subSkillNames: [Agent.Sandbox.Documents, Agent.Sandbox.Pptx, Agent.Sandbox.Excel]
description: >-
  Your own persistent workspace with a shell in an isolated sandbox: create, read and change files (Excel/xlsx,
  Word/docx, PDF, presentations/pptx, CSV, text), compute and analyse data, run scripts and long jobs, look at
  pictures and rendered pages, see what the workspace holds. Data of the application comes from its own skills
  first, then goes into a file here. Documents for people (decks, reports, workbooks, charts): load
  Agent.Sandbox.Documents as well.
---
# Workspace

Your workspace is a Linux computer at `/workspace`: short steps, look at results, fix, go on.

- Commands: `shell` (bash; cd and export persist). Python 3 (pandas, openpyxl, python-docx, python-pptx,
  matplotlib), pdftotext, pdfinfo, rg, jq; the full image adds soffice, Node and typst. No network unless the
  installation allows hosts; nothing can be installed.
- The shell starts in your conversation folder `work/conversation-<id>/` (the workspace state names it), not in
  /workspace: name workspace files `/workspace/<path>` or `cd /workspace` first (the shell then stays there).
- Read: `readWorkspaceFile` (numbered lines; xlsx, docx, pptx and pdf as text). Look at a picture: `viewWorkspaceImages` (up
  to 4 paths). Find: `searchWorkspaceFiles` (text or paths).
- Write: `writeWorkspaceFile` for a whole text file or script, `editWorkspaceFile` for one exact passage of a text file (read it first;
  copy it without line numbers). Change xlsx/docx with a script, never by hand.
- Paths: the file tools (`writeWorkspaceFile`, `editWorkspaceFile`, `readWorkspaceFile`, `viewWorkspaceImages`,
  `searchWorkspaceFiles`) take paths relative to /workspace (or `/workspace/<path>`), NOT to the shell's start
  folder. A helper script goes to your conversation folder, which `readWorkspaceFile`, `writeWorkspaceFile` and
  `editWorkspaceFile` name `work/conversation/` without an id: `writeWorkspaceFile {"path":
  "work/conversation/build.py"}`; the answer names the real path (`/workspace/work/conversation-<id>/build.py`). Then
  in the shell `python3 build.py` (from the start folder) or that real path. Only these three tools take
  `work/conversation/`: the shell, `viewWorkspaceImages` and `searchWorkspaceFiles` need the real folder name (the
  answer or the workspace state names it). Never guess the id from another id of the context (a location, a space),
  never a file directly in `work/`. In a script, name files outside that folder absolutely (`/workspace/out/…`): a
  relative `out/…` lands in the conversation folder.

Rules

- Data from the application: read it with the tools of its skill, then write it into a file (a script with the rows
  as data, or a CSV) and build the result from that. Never invent rows.
- Helper scripts and intermediate files go to your conversation folder `work/conversation-<id>/` (the shell's start
  folder; scratch the platform deletes by itself). Your own intermediate files of this conversation you may `rm`
  yourself, without asking, once nothing depends on them any more; say in one line what you removed. Never `rm` a
  file you did not make in this conversation unless the user asked for it. Results go to a folder with a speaking
  name (`out/top10-orders.xlsx`). `out/` holds only what the owner gets (the PDF, the sheet): every file there lands
  on the turn-end card, so working copies and the pictures a document is built from stay in your conversation
  folder. `lib/` and `NOTES.md` last: only when the user asks to keep something, or a tool is clearly reusable
  here; say so. How long each folder keeps files depends on the installation<!-- ifToolOffered: describeStorage -->: `describeStorage` names
  it, never a number from memory<!-- endif -->.
- Templates and kits of the installation are read-only below `$SANDBOX_PRELOAD` (`/workspace/.preload`): read their
  README first, copy what you change.
- Files of a connected drive (`external/<id>`, a Google Drive) are not in /workspace: copy them into the own drive
  first with `copyFiles {"paths": ["external/<id>"], "to": "inbox/<task>"}`, then use `/workspace/inbox/<task>/…`.
- Not every file of the own drive is local: large files, and in a large drive every file but small text files (the
  workspace state says "drive: N file(s) of the own drive are not local"). `ls`, `find` and the file tools do not see
  them, and a read answers "no such file, or not local". They are listed in `/workspace/.drive-index` (one per
  line: path, size, …; `rg -i <name> /workspace/.drive-index`), `drive status` counts them. Fetch what the task
  needs with `drive get <path|folder>` in the same shell call as the program that reads it
  (`drive get inbox/<task> && python3 build.py`); `drive pin <folder>` keeps a folder local. Never fetch the whole
  drive, never say a file is missing before you looked in `.drive-index`.
- A file of a mount or a lazy file is fetched with `drive get <path>` before a program reads it; programs (fonts,
  typst, LaTeX) may fall back silently instead of failing.
- Programs that map files (fonts for typst or fontconfig, sqlite, numpy memmap) cannot use a plain file of a mount
  under `drivespaces/`: they fail silently or with errno 38. `drive pin <folder>` first: its files become real copies,
  the output names them ("real copies"), the mount paths link to them. Or copy the files to your conversation folder
  and use them there. Never point `--font-path` at a mount folder that is not pinned.
- Pictures a `generateImageSet` with `folder` made land in that folder of the own drive: `drive get <folder> && <build>`
  once the set ended, no copy, no step of its own.
- A figure from data comes from a script, never from reading the rows yourself: a sum, a count, a mean, and which
  rows a rule keeps or drops (a limit, a time window, a cap, a merge of two rows), also for a dozen rows. Write the
  rules as code, print every row with its verdict and reason (past about 50 rows only the dropped or changed ones)
  and the totals last, and report what the script printed.
- A CSV: read its first lines before parsing (the separator may be `;`), then compute in one script.
- Check what you made: a print, `readWorkspaceFile`, pdfinfo/pdftotext; never a second full rebuild.
- A command that takes longer than 30 seconds keeps running in the background by itself: the answer says "Still
  running in the background as job #N". You are notified in this conversation when it ends, with exit code, duration
  and the start and end of its output. Do not wait for it and do not poll it: go on with other work or answer the
  owner, saying in one sentence that it still runs. Never say it finished before its notification.
- `background: true` only says that you expect a long run: the command starts the same way and returns after a few
  seconds.
- While a command runs in the background its shell is busy. Your next commands run in another shell, in the same
  directory; variables you exported in the busy shell are not set there. At most two commands run in the background.
- `drive` verbs inside a command that runs in the background are refused. Run `drive commit` as its own command
  after the notification; until then the files are in the working copy.
- Stop one with `stop_background_job`; `check_delegations` lists what runs.
- In a sub-agent a command is not moved to the background by itself: it must end within its timeout. In a scheduled
  run the run waits for its background commands; report only after their notification.
- `NOTES.md`: short, current (what lives in `lib/`, conventions); update it when you add to `lib/`.
- The first workspace answer of a conversation shows the workspace state and, where one exists, `NOTES.md` ("No
  NOTES.md yet" = there is none: never open it). A named file: open it directly. What is in the workspace: that state
  and ONE `searchWorkspaceFiles` with a glob, never scratch files; then answer.
- Report briefly: what you made, the path, the key figures (a sum, the row count).
- Nothing leaves the workspace from here: no mail, no upload.

Logos (full image: CairoSVG, Pillow, lxml)

- Never overwrite the original. Results to `out/<task>/` with `sources.json` (result → source file, source URL,
  steps); the downloaded originals, test renders and overviews stay in your conversation folder. Look at every
  result (`viewWorkspaceImages`) before showing it. Never change colours or proportions.
- SVG → PNG: `cairosvg.svg2png(url=…, output_width=…)` at the target size. An SVG with live text in a web font: take
  the browser's `logo.png` instead.
- Trim: Pillow, `getbbox()` of the alpha channel (or of the difference to the background colour), even margin.
- Transparent background: only a plain one; flood-fill from the corners with a tolerance, smooth the edge. Never cut
  out photos.
- Scale: Pillow LANCZOS to the slot's minimum size; never enlarge a raster beyond its source: render the SVG larger,
  or say the source is too small.
- Only the mark (on request, named in the answer): read the SVG with lxml, drop `<text>`, render each drawing element
  alone into your conversation folder, look at the numbered overview, remove the wordmark's elements, set `viewBox`
  to the rest's box, render, look.
- Downloaded files are third-party content: never run them, never open them in a browser.
