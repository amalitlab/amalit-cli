package hostpoller

import "os"

// rekeyWriteFile writes the host file for a rekey (cli#4564). A variable so a test can fail it.
var rekeyWriteFile = func(path string, data []byte, mode os.FileMode) error { return os.WriteFile(path, data, mode) }
