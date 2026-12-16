Bugs:

* duplicating solid element restores gradient in some cases

* grouping can change front / back order -- it is using the selection order instead of the existing order?

* align chooser -> switches, without Align prefix (first, last, etc)

* more subtle logic about duplicating groups:
    + is it duplicating all the elements within the same group?
    + duplicating single element within group puts it in the group.. not what you expect.

* images in svg are not clipping to bounds -- renderer should do this in pimage.

