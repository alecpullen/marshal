# Studio: finishing the Order page and the Picture review sheet

The Order page (#847) and the Picture review sheet (#830) work, and six
details differ from the approved pictures or from the rest of the Studio.
The approved pictures are attached to this item: 4 and 5 are the phone, 6 is
the priority menu.

## What changes

- **O1** *Next* on the Order page is green, as in picture 4. It is the one mark
  that says where work goes, and grey does not stand out.
- **O2** In the add sheet, *Model* and *Effort* are fields as wide as the sheet,
  the value at the left and the chevron at the right, as in picture 5. Today
  they are small and centred on a phone.
- **O3** A menu keeps a small gap to the window's left and right edges. Today
  an item's priority menu touches the right edge.
- **O4** *Change the order* in the priority menu is drawn as a way to another
  page: under a line, in the accent colour, as in picture 6.
- **O5** On a phone the chosen side of *Builds / Reviews* fills its half of the
  outline from top to bottom. Every `Segmented` has this fault, so the kit's
  piece is fixed.
- **O6** In the Picture review sheet the switch is at the right end of its row,
  as on the Order page, and the words *On* and *Off* beside it go: the switch
  already says it.

## What does not change

- What any control does, the wording of the choices, and the daemon.
- `RowItem.trailing`, which other lists use under a description.
- A wide window's `Segmented`, and every other `Btn`.
