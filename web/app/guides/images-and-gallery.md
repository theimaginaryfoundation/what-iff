---
title: Images & Gallery
summary: Make and edit images, show what to change with Mark up, organize the Gallery into folders, and draw diagrams.
description: Make and edit images with your WhatIff personality: quality and shape, reference images, Mark up, the Gallery and folders, diagrams, and what images cost.
intro: Ask for pictures, edit them by pointing at what to change, and keep everything organized in your Gallery.
section: getting-started
order: 40
editions: [oss, hosted]
covers: [web/app/src/app/features/gallery, web/app/src/app/features/diagrams, web/app/src/app/features/file-workspace/markup, web/app/src/app/shared/ui/remote-pictures]
---

## <a id="make"></a>Making Images

Just ask. "Draw a cosy reading nook with rain on the window" or "make me three logo ideas for a bakery called Crumb" is enough. Your personality writes the image prompt, picks the details, and the pictures appear in the thread a few moments later.

Your personality decides these for each request, and you can steer any of them in plain words:

- **How many:** up to 4 images at once ("give me four options").
- **Shape:** square, landscape or portrait ("make it wide, like a banner").
- **Quality:** low, medium or high. Low is the default and is fine for ideas and drafts. Ask for high quality when you want a keeper; it costs more.
- **Where it goes:** a folder in your Gallery ("put these in a folder called Bakery").

### <a id="provider"></a>Choosing the image provider

If more than one image provider is available, you can choose which one makes your images in **Profile & Settings → Profile → Image generation → Image provider**. The options are **OpenAI (GPT Image)**, **Google (Gemini image)**, **Z.ai (GLM-Image)** and **Qwen (Qwen-Image)**. You can also switch it for a single thread from the **Generate Image** tool in the thread's **Tools** tab. Each provider has its own style and price, so it's worth trying a couple.

Portraits and expressions always use OpenAI, whatever you pick here.

## <a id="edit"></a>Editing an Image

To change an image you already have, ask in the same thread: "make the sky stormier" or "put a hat on the cat". Your personality uses the image as the starting point and changes only what you asked for, as far as the model can.

You can also hand it up to three reference images to work from, such as a photo of your dog, a colour palette, or a sketch of the layout you want. Attach them to your message (or type `/gallery` to pick from your Gallery) and say what each one is for.

**Only OpenAI and Google can edit images.** If your provider is Z.ai or Qwen, your personality will tell you to switch providers first.

### <a id="markup"></a>Show it what to change: Mark up

Sometimes it's easier to point than to explain. Mark up lets you draw on an image to show exactly where and what to change:

1. Click an image in the thread to open it beside the conversation.
2. Select **Mark up**.
3. Use **Area to change** to paint over the parts that may change. Everything you don't paint stays as it is.
4. Use the **Pen** to draw or write notes on top: circle the lamp, draw an arrow, write "bigger". Pick a colour that stands out. **Size**, **Undo** and **Clear** help you tidy up.
5. Select **Add to message**, then type what you want ("make the circled lamp brass, and fill the painted area with bookshelves") and send.

Your original image is never changed. Mark up attaches a copy along with your painted area and your notes, and the edit comes back as a new image.

Want to start from a doodle instead? In the thread's **Files** tab, or the **+** menu in the message box, **New canvas** gives you a blank page to sketch on. The sketch is saved in a **sketches** folder and attached to your message, ready for "turn this into a proper floor plan".

Mark up works on PNG, JPEG and WebP images, from the thread's file panel.

### <a id="photo-editor"></a>Quick fixes without AI

For a crop, a brightness tweak or a filter, open the image in the Gallery and choose **Edit image**. This is a regular photo editor (Adjust, Finetune, Filters, Annotate, Resize). It changes the file directly, doesn't involve your personality, and <!-- slot: edit-cost -->doesn't cost anything<!-- /slot -->.

## <a id="gallery"></a>The Gallery

**Gallery** in the sidebar holds every image your personalities have made, every image you've imported, and your other files. The same file shows in the thread where it was made and in the Gallery; there's only ever one copy.

- **Find things:** search by name, prompt or thread. Filter by **All**, **Images** or **Files**, by **Generated** or **Imported**, and by personality. Switch between **Grid** and **List**.
- **Add things:** **Import file** adds an image, diagram or other file from your device.
- **Open one** to rename it, download it full size, move it to a folder, start a new thread with it, add it to an existing thread, use it as an expression (**Assign as expression**), or delete it.
- **Expression Manager**, the switch at the top, shows the expression images for each personality.

**Deleting is permanent.** A deleted file can't be recovered, and threads that used it lose access to it.

### Folders

- **New folder** starts one. It sticks around once something is moved into it.
- Drag files onto a folder or onto the breadcrumb path to move them, or choose **Select** and then **Move to folder…** to move several at once.
- **Show all** flattens everything into one view; **Show folders** goes back.
- Folders can nest up to 8 levels deep.
- A folder with an `index.html` in it can be opened as a little website with **Open as site**.

Your personality can organize files too. Ask "move the bakery logos into Bakery/Final" or "rename that one to crumb-logo-v2" and it will move or rename them. Moving and renaming never copies or deletes anything. Personalities in [sandboxed threads](sandboxed-threads.md) can't do this.

## <a id="other-sites"></a>Pictures From Other Websites

A reply or a Markdown file can include a picture that lives on another website. WhatIff doesn't load it by itself, because loading it tells that website you're looking. You see a link such as **Show image from example.com** instead: select it to show the picture. If the picture can't be shown there, the link opens it in a new tab, as it always does in files opened from a share link. Images your personality makes, and files you attach, always show.

A diagram written in Mermaid that may use something from another website waits in the same way: select **Draw diagram** to see it.

## <a id="cost"></a>What It Costs

<!-- slot: cost -->
Your image provider bills each image to your own key, at its own price for the model and quality. Edits are billed like new images.
<!-- /slot -->

**Tip:** draft at low quality until you like the idea, then ask for the final version at high quality.

## Limits

- Up to 4 images per request.
- Up to 3 reference images per edit, plus a painted area from Mark up.
- Reference images must be PNG, JPEG or WebP, up to 20 MB each.
- Uploads can be up to 30 MB. Large uploaded images are scaled down to 2048 pixels on the long side.
- An image with a very large number of pixels is refused with "The image is too large to process". Ordinary camera and phone photos are fine. Make the image smaller, or, if it is a progressive JPEG (an export option in photo editors), save it as a standard one, and try again.

## Diagrams

Pictures aren't the only thing your personality can draw. For flowcharts, org charts, system maps or a family tree, ask for a diagram: "draw a diagram of how our onboarding works." It makes a draw.io (`.drawio`) file, lays it out neatly, and can keep editing it as you talk ("add a step for payment between signup and welcome").

Diagrams open in the file panel. You can edit them yourself in the full draw.io editor, comment on them, and download them as **PNG** or **SVG**; both downloads can be reopened in draw.io later as editable diagrams. [File Workspace](file-workspace.md) has more on working with files side by side.

Your personality only edits its own diagrams, or one of yours that you've asked it about in a comment. Anything else, it can look at but won't change.
