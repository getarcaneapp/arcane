package update

import (
	"fmt"

	kit "kit.getarcane.app"
	"kit.getarcane.app/sys/crypto"
)

func ApplyChanged[T comparable](target *T, value kit.Option[T]) bool {
	next, ok := value.Get()
	if !ok || *target == next {
		return false
	}

	*target = next
	return true
}

func ApplyNullable[T comparable](target **T, value kit.Option[T]) bool {
	if kit.PointerToOption(*target) == value {
		return false
	}

	*target = value.ToPointer()
	return true
}

func ApplyEncrypted(field *string, plaintext string) (bool, error) {
	if plaintext == "" {
		if *field == "" {
			return false, nil
		}
		*field = ""
		return true, nil
	}
	if *field != "" {
		if current, err := crypto.Decrypt(*field); err == nil && current == plaintext {
			return false, nil
		}
	}
	encrypted, err := crypto.Encrypt(plaintext)
	if err != nil {
		return false, fmt.Errorf("failed to encrypt credential: %w", err)
	}
	*field = encrypted
	return true, nil
}
