package agent

// The runner's disk, as the only bound a job tree has.
//
// A job's workspace is a bind mount from the host: the runtime cannot quota it, and a
// filesystem quota there would need root and a filesystem that supports one. What the
// runner can promise is that it notices, so a job that writes without a bound costs
// that job instead of the machine. The reserve is one query of the filesystem holding --dir,
// checked while a command runs, and reported with the numbers.

// diskLow reports whether the filesystem holding dir has less than reserve bytes
// free. A reserve of zero disables the check, which is what a runner whose --dir is
// on its own sized filesystem may choose.
func diskLow(dir string, reserve int64) (free int64, low bool, err error) {
	if reserve <= 0 || dir == "" {
		return 0, false, nil
	}
	free, err = freeBytes(dir)
	if err != nil {
		return 0, false, err
	}
	return free, free < reserve, nil
}
