package markup

// Version is saved with the HTML of each message. Raise it when the HTML changes.
const Version = 3

// Unsafe lists the versions whose HTML must not be shown any more. Those messages are
// shown as they were written.
var Unsafe = []int32{}
