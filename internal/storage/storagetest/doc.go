// Package storagetest holds the tests that every storage backend must pass.
//
// The rules of storage.Storage and of storage.RuleStore are written here
// once. A backend's test package calls RunStorage and RunRuleStore with a
// function that builds an empty store (docs/go-guide.md, section 8.6). A
// test that is true for one backend only stays in that backend's package.
//
// Every block the suite writes holds at least one event, and no block ID is
// written twice. Outside those limits the backends differ, and the interface
// does not say which of them is right. This is not a full list of their
// differences: a rule that no case here checks may hold for one backend only.
package storagetest
