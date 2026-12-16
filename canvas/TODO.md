Bugs:

* duplicating solid element restores gradient in some cases

* more subtle logic about duplicating groups:
    + is it duplicating all the elements within the same group?
    + duplicating single element within group puts it in the group.. not what you expect.

* images in svg are not clipping to bounds -- renderer should do this in pimage.

