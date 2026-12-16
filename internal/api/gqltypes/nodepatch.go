package gqltypes

// NodeClassificationPatch is updateNodes' shared patch (hadron-cli#4068). It is
// bound rather than generated because each field has more wire states than
// genqlient's optional pointer: an absent key preserves, objectType and seq
// clear with an explicit null, and tags clear with an empty list. A map says
// exactly what is sent: a key is present only when the caller asked for it.
type NodeClassificationPatch map[string]any
