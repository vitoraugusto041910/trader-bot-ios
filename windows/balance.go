package main

import (
	"fmt"
	"math"
)

// v2.4 — saldo fictício inicial escolhido pelo usuário ($10 .. $1.000.000).

// validateStartingUSD arredonda para centavos e valida os limites.
func validateStartingUSD(v float64) (float64, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("valor inválido")
	}
	v = math.Round(v*100) / 100
	if v < MinStartingUSD || v > MaxStartingUSD {
		return 0, fmt.Errorf("o saldo fictício deve ficar entre $%.2f e $%.2f", MinStartingUSD, MaxStartingUSD)
	}
	return v, nil
}

// validSavedStartingUSD: estados antigos sem starting_usd (0) ou fora dos limites voltam ao padrão $100.
func validSavedStartingUSD(v float64) bool {
	return !math.IsNaN(v) && v >= MinStartingUSD && v <= MaxStartingUSD
}

// SetStartingBalance define um novo saldo fictício inicial e reinicia a simulação com ele.
func (e *Engine) SetStartingBalance(v float64) error {
	v, err := validateStartingUSD(v)
	if err != nil {
		return err
	}
	e.mu.Lock()
	if e.realModeLocked() {
		e.mu.Unlock()
		return fmt.Errorf("em Operação Real o saldo da MEXC não pode ser alterado")
	}
	e.startingUSD = v
	e.resetSessionLocked(fmt.Sprintf("Saldo fictício definido: %s · simulação reiniciada", formatUSD(v)))
	e.saveStateLocked()
	e.mu.Unlock()
	return nil
}

// formatUSD formata como "$1234.50" (mesmo padrão da interface).
func formatUSD(v float64) string {
	return fmt.Sprintf("$%.2f", v)
}
