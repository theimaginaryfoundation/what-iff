---
title: File Workspace
heading: The File Workspace: Work on Files Together
summary: Open documents, spreadsheets, PDFs and more beside your thread, and edit them together with your personality.
description: Open, read and edit the files in a conversation right beside the thread: documents, spreadsheets, slides, PDFs, images, Markdown and code, and what your personality can read.
intro: Open any file beside the thread, edit it and save. Your personality sees the new version on its next reply.
section: files-and-notebooks
order: 10
editions: [oss, hosted]
covers: [web/app/src/app/features/file-workspace, web/app/src/app/features/office]
---

Working on a file with an AI used to be a relay race: upload it, get a version back, download it, tweak it somewhere else, upload it again. The file workspace cuts out the laps. Every file in a conversation opens right beside the thread, in a proper viewer or editor for its kind. That includes the files you attached, the ones your personality looked up, and the ones it wrote.

For text-based files (Markdown, plain text, code, CSV, JSON, YAML), your personality sees what you see. When you save, its next reply works from your saved version.

Word documents, spreadsheets, slides and notebooks work too, with one difference: your personality reads their text, not how they look. It gets headings, lists, tables, cell values, speaker notes and code, but not page layout, pictures or charts. See [What your personality reads](#what-it-reads).

> **Good to know:** to read a PDF, or to look closer at any file than its text, your personality needs the **Shell Exec** tool, which opens files with code in a private workspace for the thread. Not every WhatIff has it: look for **Shell Exec** in the thread's **Tools** tab, and check that it's ticked. Without it, paste the part you're working on into your message, or ask for a Markdown version you can both edit.

## How It Works

Select a file in a message, in the **Files** tab of the context panel, or in your Gallery, and it opens in the workspace in view mode. Select **Edit** to change it, **Save** to write your changes back, and **Done** to go back to viewing.

A few things to know from the start:

- **Saving changes the file everywhere.** A file attached to three messages and sitting in your Gallery is still one file. Save it once and every copy shows the new version.
- **Your personality reads what you save.** Its search over your files picks up the new text, so the next reply sees your edits.
- **You can edit any of your files, including the ones your personality wrote.** Your personality changes its own files, and one of yours only after you invite it in a comment. More on that in [How your personality's edits show up](#agent-edits).
- **There's no version history yet.** Save replaces the file. To keep the original, use **Save as…** instead.

## <a id="ideas"></a>Things You Can Do There

- **Tighten a cover letter together.** Paste the paragraph you're stuck on, ask for suggestions, then open your `.docx` beside the thread and make the changes you like, with its headings, styles and page layout intact.
- **Fix the numbers, then ask about them.** Open last month's budget spreadsheet, correct a few cells and adjust a pivot table. Save, then ask what stands out.
- **Mark up a contract.** Open a PDF, highlight the clauses you're worried about, add a note or two, save, and ask your personality to explain each highlighted section.
- **Keep a living notes file.** Ask your personality to start a Markdown file for a project. Read it formatted beside the chat, and edit it yourself whenever you want to set the record straight.
- **Polish a deck.** Open a `.pptx`, fix a typo on slide four, reorder a couple of slides and add a new one, without leaving the conversation.
- **Show, don't tell.** On an image, choose **Mark up** and draw exactly what you want changed, then describe it in your message.
- **Run a notebook.** Jupyter notebooks open here too, and can run Python right in your browser. See the [notebooks guide](notebooks.md).

## <a id="opening"></a>Opening a File

### 1. From a message

Select an attachment or image card in any message to open it in the workspace. A file your personality just made is one tap away. Attachments still have their own download button if you just want the file.

### 2. From the Files tab

In a thread, open the context panel and choose the **Files** tab. Under **Files the agent sees** is every file your personality is working with in this thread, and why it's there:

- **Attached**: it's on a recent message.
- **Recalled**: your personality looked it up from your files in this thread.
- **Produced**: a tool made it during the latest reply.
- **Agent file**: your personality wrote it in this thread.
- **Skill**: it belongs to a skill your personality has loaded.

If two files share a name, only the newest is in your personality's workspace. The older one is grayed out and marked **Replaced by a newer file**. Select any row to open it.

You can also bring files in from here. **Upload** adds a file from your device and **From gallery** picks one you already have. Either way, it's listed under **With your next message** (marked **Not sent yet**) and goes along with the next thing you send. **New canvas** gives you a blank page to sketch on and add to your message.

![The Files tab in the context panel, headed Files the agent sees, with Upload, From gallery and New canvas buttons, a pending brief.pdf under With your next message, and three files in the thread labelled Attached and Agent file](images/file-workspace/files-tab@2x.png)
*The Files tab shows what your personality is working with, and why.*

### 3. From your Gallery

Every file you own lives in your Gallery, and selecting one opens the same workspace. Here the toolbar adds the Gallery's own actions: rename, **Move to…** a folder, **Delete**, and **Prev** and **Next** to step through your files. From a chat, **Open in gallery** jumps to the file in your Gallery. From the Gallery, **Open its thread** takes you to the conversation it came from.

### <a id="layouts"></a>Where it opens

The workspace fits your screen:

<!-- table: How the file workspace is laid out at different screen sizes. -->
| Screen | Layout | Editing |
| --- | --- | --- |
| Large (1280px and wider) | Docked beside the thread. Drag the edge to resize it, or choose **Expand to full screen**. | Yes |
| Tablet-sized (768 to 1279px) | A full-size panel over the chat. Press Escape to close it. | Yes |
| Phone | Full screen, in place of the thread. | View only |

WhatIff remembers the open file and your layout for each conversation, so your file is waiting when you come back to a thread. The address bar updates too, so you can bookmark or share a link that opens a file. Back closes it.

## <a id="editing"></a>Editing Side by Side

### 1. Select Edit

With the file open, select **Edit** in the workspace toolbar. Documents, spreadsheets, slides, PDFs and notebooks switch to editing in place. Text, Markdown and code open in a code editor, and images open in an image editor. Files with no editor, such as archives, only offer **Download**.

![A Word document open for editing in the workspace beside the conversation, with the personality's suggested rewrite in the thread on the left and Save, Save as and Done buttons in the workspace toolbar](images/file-workspace/docx-side-by-side@2x.png)
*Editing a Word document next to the conversation about it.*

### 2. Make your changes

Each kind of file gets an editor that fits it:

- **Word documents** show as pages, the way they print, with headings and styles as Word has them. In edit mode, **Show guides** draws the page margins and the edges of borderless tables.
- **Spreadsheets** keep formulas, formatting, merged cells, frozen panes, comments and more. Above the grid, **Charts**, **Pivot tables** and **Slicers** each open an editing panel, and charts redraw as the cells change. A cell whose `IMAGE` formula points at another website names that website instead of loading the picture; the formula stays in the file.
- **Presentations** have a slide rail and a canvas: edit text in place, move, resize and rotate shapes, and add, copy, delete or reorder slides.
- **PDFs** get annotation tools: **Select**, **Highlight**, **Draw** and **Text**, with a color picker. Annotations are written into the PDF itself.
- **Images** (PNG, JPEG and WebP) can be cropped, rotated, resized, annotated and filtered.
- **Markdown** opens in a code editor with a live preview beside it. **Text and code** get syntax highlighting.

### 3. Save, or Save as

Select **Save** to write your changes over the file. To keep the original, select **Save as…**, give the new file a **Name** and, optionally, a **Folder** (leave it blank for the top level), then select **Save**. From a chat, the new file is attached to your next message, so your personality gets it when you send.

If you try to leave with unsaved changes, WhatIff asks first, so closing the panel by accident won't lose your work.

### <a id="fidelity"></a>What saving keeps

Office files are full of things no editor shows you all at once: masters and themes, macros, tracked changes, embedded objects. WhatIff's rule is that **saving never quietly loses what the editor doesn't handle**. Only the parts you edited change, and the rest of the file is carried through as it was. A file you open but don't change stays exactly as it was.

If a file contains something the editor keeps but can't show or change, a notice at the top says so. In the rare case that saving would drop something, WhatIff asks first with **Save over the original?** and names what would be lost. Choose **Save anyway** or, to be safe, **Save as…** a new file.

![A spreadsheet open for editing with a bar chart on the grid and the Pivot tables panel open, showing Region in Rows and Sum of Revenue in Values](images/file-workspace/spreadsheet-pivot@2x.png)
*Charts, pivot tables and slicers each have their own panel.*

### Renaming and downloading

In view mode, the pencil button (**Rename this file**) changes the file's name. If that name is already taken in the folder, choose another. The download button (**Download this file**) always gives you the latest saved version.

### <a id="sharing"></a>Sharing a link

If your WhatIff has sharing set up, **Share** makes a link that people without an account can open. They see the file as it is now and can't change it. Tick **Require a passcode** if they should have to type one.

A web page in a folder is shared as a web app, with every file in that folder and the folders inside it, including ones you add later. To end a link, open **Share** again and select **Stop sharing**, or use **Shared** on the Config side of the sidebar, which lists all your links.

## Comments

Leave a note on a sentence, a cell, a slide or a line of code, reply to it, and mark it done when it's handled. Comments work while you're viewing a file as well as while you're editing it.

### 1. Add a comment

Select what the comment is about, then select **Comment** in the workspace toolbar, press **Ctrl+Alt+M** (**Cmd+Option+M** on a Mac), or right-click and choose **New comment**. Write it in the **Comments** panel and post it.

- **Documents:** on the selected text, or the word at the cursor.
- **Spreadsheets:** on the selected cell, one thread per cell.
- **Slides:** on selected text or a shape, or on the whole slide.
- **Text, Markdown and code:** on the selected text.
- **Images:** on the whole image.
- **Web pages:** select **Comment**, then an element of the page.
- **Diagrams:** on the whole diagram, or on the element you chose.

PDFs and notebooks don't have comments; PDFs have annotations instead.

### 2. Reply, resolve, reopen

Select **Comments** in the toolbar to show the panel. Selecting a thread there jumps to what it's on, and selecting commented content in the file picks its thread. Each thread has **Reply** and a **Resolve** check mark. Resolved threads hide until you select **Show resolved**, where **Reopen** brings one back. Right-clicking commented content offers **Reply to comment** and **Delete comment**.

### 3. Bring in your personality

Type `@` in a comment and pick your personality, the way you'd mention a person. The comment goes to the thread as a message, with a link that opens the file at that comment. Your personality answers in the chat and can reply in the comment thread, and the pills on its reply open the comments it wrote. Mentioning it also lets it edit that file; see [Letting it edit one of your files](#comment-edits).

You can mention your personality only while the file is open from a thread. Comments made in your Gallery stay between you and the file.

### Where comments are kept

- **Word, Excel and PowerPoint** keep comments inside the file, so they open in Office too, and Office comments show up here. Commenting while viewing saves the file straight away.
- **Text, code and images** keep comments beside the file. Comments on text stay on their words as the file is edited, by you or your personality.
- **One set of comments per file.** A file from your Gallery used in a thread shares its comments with the Gallery copy.

## <a id="agent-edits"></a>How Your Personality's Edits Show Up

You and your personality share the files, but not quite the same pen:

- **You can edit anything you own.** That includes files your personality wrote. They're yours, too.
- **Your personality edits its own files, and yours only when you ask in a comment.** Your files are read-only to it until you mention it in a comment on one (see below). Otherwise, if you ask it to change your document, it writes its version as a new file and leaves yours untouched. To learn how your personality creates, edits and organizes its own files, see [Files & Entities](agent-files-and-entities.md).
- **New files land in the conversation.** Files your personality writes for itself show up in the **Files** tab, labeled **Agent file**, and in your Gallery. Files it makes with **Shell Exec**, where you have that tool, are also attached to its reply.
- **The Files tab refreshes** when you send a message, when you come back to the app, and after you save.

When your personality replies in a file's comments, the open file refreshes on its own, unless you have unsaved edits. If it changes a file without commenting on it, close and reopen the file to see the new version.

### <a id="comment-edits"></a>Letting it edit one of your files

When you mention your personality in a comment on one of your files (see [Comments](#comments)), it can also edit that file:

- **Only that file, only that thread.** Your personality in other threads, and other personalities, still can't change it.
- **Only when you're asking.** Scheduled jobs, webhooks and relayed chats (such as Discord) can't use it.
- **Text and comments.** It can change the text of text-based files, and reply to or add comments on any file. It can't rename, move or delete your file.
- **You can take it back.** While it's allowed, the workspace toolbar shows ***Name* can edit this file**. Select **Revoke** to stop it.

There's no undo for its edits yet: the previous version isn't kept. If you might want the original back, **Save as…** a copy first.

### <a id="conflicts"></a>When you both changed it

Every save checks whether anyone else saved the file since you opened it. If your personality (or you, in another tab) got there first, you'll see **The file changed**, with three choices:

- **Reload** shows the newer version and drops your edits.
- **Save as…** keeps both: yours becomes a new file.
- **Overwrite** replaces their version with yours.

When in doubt, **Save as…** is the one you can't regret.

![The file changed dialog, explaining that the file was saved since you opened it, with Reload, Save as and Overwrite buttons](images/file-workspace/conflict@2x.png)
*Nobody's edits are lost without you choosing.*

## <a id="formats"></a>Supported Formats

<!-- table: File types the workspace can show and edit. -->
| Kind | File types | What you can do |
| --- | --- | --- |
| Word documents | `.docx` | View as pages and edit text, formatting, lists and tables. Tracked changes, comments, footnotes and content controls are kept. |
| Spreadsheets | `.xlsx` | Cells, formulas, formatting, conditional formatting, validation, comments, charts, pivot tables and slicers. |
| Tables | `.csv`, `.tsv` | Open in the spreadsheet editor. |
| Presentations | `.pptx` | Edit text, shapes, images, tables and charts; add, copy, delete and reorder slides. |
| PDF | `.pdf` | Pages, text search and zoom; highlight, draw and add text annotations. |
| Images | `.png`, `.jpg`, `.webp` (edit); `.gif` (view) | Crop, rotate, resize, annotate, filters. **Mark up** to sketch changes for your personality. |
| Markdown | `.md` | Read formatted or raw; edit with a live preview. |
| Diagrams | `.drawio`, `.mermaid`, `.mmd`; Visio `.vsdx` becomes `.drawio` on upload | draw.io diagrams open and edit in a diagram editor, and download as PNG or SVG. Mermaid files are shown drawn, and edit as text. Your personality can draw diagrams too; see [Diagrams](images-and-gallery.md#diagrams). |
| Web pages | `.html`, `.htm` | Shown as a page, with **Page** and **Source** to switch. The page's scripts run in a frame of their own, away from your account. Edit it as code. |
| Text and code | `.txt`, `.json`, `.yaml`, `.py`, `.js`, `.ts`, `.go`, `.sql` and many more | Syntax-highlighted viewing and editing. SVG is shown as source, never run. |
| Jupyter notebooks | `.ipynb` | Read, edit and run cells. See [Jupyter Notebooks](notebooks.md). |
| Everything else | `.zip`, `.tar`, older `.doc` and other binaries | A badge and a **Download** button. |

### <a id="what-it-reads"></a>What your personality reads

When you attach one of these, your personality gets its text with your message. It can also find it later by searching or by name.

<!-- table: What your personality can and can't read in Word, Excel, PowerPoint and notebook files. -->
| File | It reads | It doesn't see |
|---|---|---|
| Word | Headings, paragraphs, lists, tables, footnotes | Page layout, pictures, headers and footers, deleted text in tracked changes |
| Excel | Every sheet's cell values, with dates and the last saved result of each formula | Charts, colors and other formatting |
| PowerPoint | Slide titles, text, tables and speaker notes, in order | Pictures, charts, SmartArt and how a slide looks |
| Notebooks | Cells, and the text their code printed | Charts and pictures in the outputs |

- **Long files come in parts.** Your personality gets the start of a long file with your message and looks up the rest when it needs it. Past about two million characters, the rest of a file isn't read.
- **Some files can't be read:** ones with a password, and the older `.doc`, `.xls` and `.ppt` formats. Save a copy as `.docx`, `.xlsx` or `.pptx` without a password.
- **Files you added a while ago** can be read when you mention them by name. To have searches find them too, edit and save the file, or upload it again.

### <a id="limits"></a>Limits worth knowing

- **Files up to 30 MB** can be uploaded and saved.
- **Phones are view only.** Every kind of file opens on a phone; editing needs a tablet or a bigger screen.
- **Long text files** show their first 1 MB; download for the rest. Very long Markdown is shown raw rather than formatted.
- **No version history.** Save overwrites. **Save as…** is your safety net.
- **Word:** table borders can't be edited here, table-style shading (like banded rows) isn't shown, and tracked changes can't be accepted or rejected. New typing isn't tracked. Cropped or rotated pictures are shown whole and upright, and a table of contents shows its last saved entries; both are kept as they were in the file, and Word updates the contents.
- **Excel:** some advanced pivot tables (calculated fields, grouped items) are kept but can't be changed here, and 3D and combination charts are kept but not editable. Three things are lost on save, and the workspace asks before it does so: a chart that has a whole sheet to itself, the charts and tables of a sheet you rename here, and a new pivot table with no fields chosen yet. New comments are signed "WhatIff user".
- **PowerPoint:** gradient and picture fills, grouped shapes, video and audio are kept but not editable. Tables, charts and groups can't be duplicated on their own; duplicate the slide instead.
- Saved files are checked with LibreOffice and common Python libraries. If Microsoft Office ever offers to "repair" one, your content is still there; please tell us about it.

## What It Costs

Opening, viewing and editing files costs nothing, because the viewers and editors run in your browser. There's no storage limit you're likely to hit.

<!-- slot: cost -->
Asking your personality about a file is billed by your model provider, just like any other message.
<!-- /slot -->

## Troubleshooting

<!-- table: Common file workspace messages and what to do about each. -->
| If you see | Try this |
| --- | --- |
| "There is no preview for this kind of file." | The workspace doesn't have a viewer for this type. Use **Download** to open it on your device. |
| "Could not load this file." | Check your connection and reopen it, or select **Try downloading it**. |
| There's no **Edit** button | You're on a phone (view only), or the file type has no editor here: GIF images, for example, are view only. |
| **The file changed** | Someone (often your personality) saved it after you opened it. Choose **Reload**, **Save as…** or **Overwrite**; see [When you both changed it](#conflicts). |
| **Save over the original?** | The editor can't keep something in the original file. Read the list it shows, then choose **Save anyway**, or **Save as…** to keep the original. |
| "Could not save the file. Please try again." | Usually a connection blip. Your edits are still in the editor; select **Save** again. |
| "File too large (max 30MB)" | The saved file would be over the limit. Remove some content, or split it into two files. |
| "Enter a file name without slashes." | In **Save as…**, put the folder in the **Folder** field and only the name in **Name**. |
| "Showing the first 1 MB. Download the file to see all of it." | The text file is longer than the viewer shows. Download it to read the rest. |
| "The editor could not load. Download the file to edit it elsewhere." | The editor didn't finish loading, often on a flaky connection. Close the file and open it again. |
| Your personality's change isn't showing | An open file refreshes on its own only when your personality replies in its comments, and not while you have unsaved edits. Otherwise, close and reopen the file. If it made a new file instead, look in the **Files** tab. |

## Coming Later

A few things aren't here yet:

- Your personality editing Word, Excel, PowerPoint and notebook files. It reads them, and can comment in the Office ones.
- Version history and undo for saves.
- Files that update live whenever your personality changes them, not only when it replies in a comment.
- Your personality proposing edits to your own files for you to approve, with a side-by-side diff.
- Accepting or rejecting tracked changes in Word documents.
