package team

// ownedByThisUser: there is no /proc to scan on Windows.
func ownedByThisUser(string) bool { return false }
