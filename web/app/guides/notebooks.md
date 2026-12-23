---
title: Jupyter Notebooks
heading: Jupyter Notebooks, Running in Your Browser
summary: View, edit and run Jupyter notebooks, with Python running right in your browser.
description: Open, edit and run Jupyter notebooks inside a conversation. Python runs in your own browser, not on our servers: here's what that means, what's available, and how your personality fits in.
intro: Open, edit and run Jupyter notebooks beside the thread. The Python runs in your browser, never on our servers.
section: files-and-notebooks
order: 20
editions: [oss, hosted]
covers: [web/app/src/app/features/notebook]
---

Jupyter notebooks are a lovely way to think out loud with data: a little prose, a little code, a chart, repeat. In WhatIff a notebook is just another file in your conversation. It opens in the [file workspace](file-workspace.md) beside the thread, where you can read it, edit it, and select **Run** to execute it.

## <a id="where-code-runs"></a>Where Your Code Runs

Your code runs **in your web browser, on your own device**. When you select **Run**, WhatIff starts a complete Python environment inside the browser tab. Under the hood, that's Pyodide (Python compiled for the web) inside JupyterLite (the in-browser edition of JupyterLab). Your cells use your computer's processor and memory, and nothing runs on WhatIff's servers.

Here's what that does and doesn't mean:

- **It's not a Jupyter server on your machine.** There's nothing to install, and you don't need Python on your computer. The notebook lives entirely inside the browser tab, so it can't see the files on your disk, other programs, or your graphics card.
- **It's not a hosted notebook service.** There's no remote kernel holding your data. Close the runner and the Python session is gone.
- **It runs in its own walled-off space.** The runner is served from a separate web address, so notebook code can't reach your WhatIff session or anything else in the app. Only the notebook itself is handed across. Each notebook starts with a clean slate, so nothing carries over from the last notebook or from another account on the same browser.

> **In short, for your privacy:** the code and data in your notebook are processed on your device. The first time, Python and any packages your code imports are downloaded from a public content network (jsDelivr). That network sees the download request, but not your code or data. Your notebook file is stored in your WhatIff account like any other file, and saving updates it there.
>
> **One thing to know:** notebook code can still use the internet, just like Python on your own computer. That's how a notebook downloads a dataset or calls a web API, but it also means a notebook could send its contents somewhere else. It can't reach your WhatIff account, but treat a notebook from someone else like any code you didn't write: read it before you run it.

## <a id="ideas"></a>Things You Can Do There

- **Explore a CSV together.** Tell your personality what's in your data and ask which questions are worth asking. Then load it with pandas and chart it with matplotlib, right next to the conversation.
- **Check its math.** When your personality walks you through a calculation, paste it into a cell and run it to see the numbers for yourself.
- **Read a notebook someone sent you.** Open a colleague's or a course's `.ipynb` on any device, phone included, and paste any step you'd like your personality to explain.
- **Learn by tinkering.** Ask for a short exercise as a Markdown cell, write your answer in the code cell below, run it, and ask for feedback.
- **Play with sliders.** Interactive widgets (`ipywidgets`) work live while the notebook is running, after a one-line install (see [What's available](#packages)).

## <a id="opening"></a>Opening a Notebook

Notebooks are `.ipynb` files, so you bring one in like any other file: attach it to a message, use **Upload** in the **Files** tab of the context panel, or open one from your Gallery. Select it to open it in the workspace.

There's no "new notebook" button yet. To start fresh, upload an empty notebook, open an existing one and use **Save as…** to make a copy, or, if the thread's **Tools** tab lists **Shell Exec**, ask your personality to make one; it arrives attached to its reply.

A notebook opens as rendered cells: Markdown as formatted text, code highlighted, and saved outputs (tables, text, pictures) underneath. This works everywhere, phones included.

![A Jupyter notebook open beside the conversation, showing a Markdown heading, a pandas code cell with a table of results, and a bar chart](images/notebooks/notebook-view@2x.png)
*A notebook opens as readable cells, with its saved outputs.*

### <a id="interactive-output"></a>Interactive charts in saved outputs

Some outputs, like Plotly or Vega charts and maps, need to run scripts to draw themselves. WhatIff doesn't run them until you ask. Select **Show interactive output (runs this notebook's scripts)** to draw them for this notebook. Each one runs sealed off in its own frame, where it can't touch the app, though it may load its charting library from the web.

Ordinary outputs are cleaned up for safety, too. Scripts and forms are removed, and only pictures stored inside the notebook are shown. Pictures hosted elsewhere aren't loaded, though links still work as links.

## <a id="editing"></a>Editing Cells

### 1. Select Edit

With the notebook open, select **Edit** in the workspace toolbar. A toolbar appears above the cells:

- **Run** starts Python (see [Running a notebook](#running)).
- **+ Code** and **+ Markdown** add a cell below the selected one.
- The cell-type buttons switch the selected cell between **Code**, **Markdown** and **Raw** (text kept as it is, never run or formatted).
- The arrows move the selected cell up and down; **Duplicate** and **Delete** do what they say.
- **Clear output** clears the selected cell's output; **Clear all** clears every cell's.
- **Undo** and **Redo** step through your changes.

![A notebook in edit mode with its toolbar of Run, + Code, + Markdown, cell type, move, Duplicate, Delete, Clear output, Clear all, Undo and Redo buttons, and one code cell open for editing](images/notebooks/notebook-edit@2x.png)
*Edit mode: select a cell, double-click to type in it.*

### 2. Edit a cell

Click a cell to select it, and double-click (or press Enter) to type in it. Press Escape to stop editing, or Shift+Enter to move to the next cell. If you know Jupyter, its shortcuts work here: <kbd>A</kbd> and <kbd>B</kbd> add a code cell above or below, <kbd>M</kbd> and <kbd>Y</kbd> switch to Markdown or code, <kbd>D</kbd> <kbd>D</kbd> deletes, and <kbd>J</kbd> and <kbd>K</kbd> (or the arrow keys) move between cells.

Editing cells doesn't run them: outside the runner there's no Python.

### 3. Save

Select **Save**, or press Ctrl+S (Cmd+S on a Mac) while typing in a cell. Your notebook is saved as a standard Jupyter file. Anything WhatIff doesn't edit (metadata, attachments, extra fields) is kept exactly as it was, so it still opens cleanly in Jupyter, VS Code or Colab.

## <a id="running"></a>Running a Notebook

### 1. Select Run

In edit mode, select **Run**. You'll see **Starting Python in your browser. The first time takes a while…** while it downloads Python. The first start takes about 20 to 30 seconds on a fast connection, and up to a minute or so on a slower one. After that, your browser has most of it cached, so it's quicker.

If the notebook was made in regular Jupyter, a **Select Kernel** dialog may appear first, and Run stays grayed out until you answer it. Choose **Python (Pyodide)** and select **Select**.

Then JupyterLab appears in place of the cells, with your notebook open. A note above it reminds you: **Code runs in your browser, not on our servers. Saving here saves the file.**

![JupyterLab running inside the workspace with the notebook's cells executed and a chart drawn, under a bar with a Back to cells button and the note that code runs in your browser, not on our servers](images/notebooks/notebook-run@2x.png)
*Run opens JupyterLab, with Python running in your own browser.*

### 2. Run your cells

Everything works as in JupyterLab: Shift+Enter runs a cell, and the **Run** menu runs them all. Code can open the notebook file by name with plain `open()`.

**Reading a data file?** Only the notebook itself is handed to the runner, so any CSV or other file your code reads isn't there yet. Use the **Upload** button at the top of JupyterLab's file browser to add it, then run your cells. Files you upload this way last only for this session, not the next time you select **Run**.

### <a id="packages"></a>What's available

- **The Python standard library**, as provided by Pyodide.
- **Common packages install themselves when you import them.** numpy, pandas, matplotlib, scipy and scikit-learn all work straight from an `import` line: write `import pandas` or `import matplotlib.pyplot as plt` and the package is fetched on first use. This only works from `import` lines. Importing by name at runtime (with `importlib.import_module`) doesn't trigger it, so add a plain `import` line first.
- **Other pure-Python packages** install with `%pip install` in a cell, for example `%pip install ipywidgets`. Run that cell first, then import the package. Interactive widgets work live once installed.
- **Not everything on PyPI.** Packages need to be pure Python or specially built for the browser. Anything that needs unported native code, a GPU, or real system access (threads, sockets, subprocesses) won't work.

### 3. Save and go back

Press Ctrl+S (Cmd+S on a Mac) inside JupyterLab to save straight to your notebook file in WhatIff, outputs included. When you're done, select **Back to cells**. It saves first, then returns you to the cell view with your new outputs in place.

The Python session lives only while the runner is open. Variables, imported packages and anything else in memory disappear when you go back to cells, close the file or leave edit mode. WhatIff asks first, so you won't lose a session by accident. The notebook and its saved outputs stay.

## <a id="personality"></a>Your Personality and Notebooks

- **Reading it takes Shell Exec.** Your personality can open a notebook's cells and outputs only with the **Shell Exec** tool ticked in the thread's **Tools** tab. Not every WhatIff has that tool. Without it, paste the cell or result you want to talk about into your message.
- **It can't run your notebook.** Running happens in your browser, so only you can select **Run**.
- **It won't overwrite your notebook.** Your personality can't change your notebook. Ask it for code, or for a new cell's contents, and paste what you like into a cell. For how it works with its own files, see [Files & Entities](agent-files-and-entities.md).

## <a id="limits"></a>Limits Worth Knowing

- **Run isn't available on phones.** Phones can read notebooks, saved outputs and all, but editing and running need a tablet or a larger screen. The mobile app doesn't offer Run yet, either.
- **Notebook format 4 only.** Very old notebooks (format 3 and earlier) need to be opened and saved in Jupyter once to upgrade them.
- **Your device does the work.** Big datasets and heavy computations are limited by your browser's memory and speed, and run slower than native Python.
- **Files up to 30 MB.** Notebooks with lots of embedded images can get large. Select **Clear all** before saving to keep them lean.
- **No version history.** Saving replaces the notebook. Use **Save as…** to keep a copy before a big experiment.

## What It Costs

Opening, editing and running notebooks costs nothing, because the code runs on your device. Asking your personality about a notebook <!-- slot: cost -->is billed by your model provider, like any other message.<!-- /slot -->

## Troubleshooting

<!-- table: Common notebook messages and what to do about each. -->
| If you see | Try this |
| --- | --- |
| There's no **Run** button | Select **Edit** first; **Run** is in the notebook's edit toolbar. Phones and the mobile app don't offer Run. |
| "The notebook runner could not be reached. Check your connection, or edit the cells without running them." | Python didn't start within 90 seconds. Check your connection and try **Run** again. Strict content blockers or a network that blocks jsDelivr can stop it from loading. |
| "This notebook uses the older format 3. Open and save it in Jupyter to upgrade it." | Open it once in Jupyter, VS Code or Colab, save it, and upload the new copy. |
| "This file is not valid JSON, so it cannot be read as a notebook." or "This file does not look like a Jupyter notebook." | The file is damaged, or isn't really a notebook. Download it and check it in Jupyter. |
| `ModuleNotFoundError` for a package | Common packages (numpy, pandas, matplotlib, scipy, scikit-learn) load from a plain `import` line. For anything else, such as `ipywidgets`, run `%pip install` with its name in a cell first, then import it. If the install fails, the package isn't available in the browser version of Python. |
| "This widget needs Python running. Open the notebook in Run to use it." | Widgets only work while Python is running. Select **Edit**, then **Run**. |
| "Interactive output (…) cannot be shown here." | That kind of output can't be drawn outside a live session. Run the notebook to see it. |
| Charts show as a button | Select **Show interactive output (runs this notebook's scripts)**; see [Interactive charts](#interactive-output). |
| My outputs disappeared after Run | Outputs reach the file only when JupyterLab saves. Press Ctrl+S before closing, or use **Back to cells**, which saves for you. |
| **The file changed** | The notebook was saved elsewhere since you opened it. See [When you both changed it](file-workspace.md#conflicts). |

## Coming Later

Not here yet: a button to create a new notebook, version history for saves, and running notebooks in the mobile app.
