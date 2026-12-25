// Package runtime implements the clients that protoc-gen-protent generates.
//
// Generated code is its only intended user: it declares each table with
// [NewTable] and embeds the builders. The methods of [Query], [Create], [Update]
// and the others are part of the generated client. The functions and types that
// put them together change with the generator, so generate the client again after
// an upgrade.
package runtime
