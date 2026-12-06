package a

/* want +1 "comment line has room for the next word within 30 columns" */
// G does
// little.
func G() {}

func F() {
	/* want +1 "comment line is longer than 30 columns" */
	// This comment is longer than the limit allows.
	_ = 0
}
