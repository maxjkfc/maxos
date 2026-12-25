// Package retirement implements the use cases of retiring the import: retiring it, and
// telling whether it is retired.
package retirement

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.uber.org/fx"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
)

// Service implements usecase.RetireImport and GetImportRetirement.
type Service struct {
	repo repo.ImportRetirementRepo
}

var (
	_ usecase.RetireImport        = (*Service)(nil)
	_ usecase.GetImportRetirement = (*Service)(nil)
)

// New returns the use cases.
func New(r repo.ImportRetirementRepo) *Service {
	return &Service{repo: r}
}

// Module provides the use cases to the Fx graph as usecase.RetireImport and
// GetImportRetirement, backed by one Service. It needs a repo.ImportRetirementRepo.
func Module() fx.Option {
	return fx.Provide(fx.Annotate(New,
		fx.As(new(usecase.RetireImport)),
		fx.As(new(usecase.GetImportRetirement)),
	))
}

// RetireImport stores that the import is retired, unless it is already, and says since
// when it is.
func (s *Service) RetireImport(ctx context.Context) (usecase.RetireImportOutput, error) {
	now, err := s.repo.Retire(ctx)
	if err != nil {
		return usecase.RetireImportOutput{}, fmt.Errorf("retire the import: %w", err)
	}
	at, err := s.repo.RetiredAt(ctx)
	if err != nil {
		return usecase.RetireImportOutput{}, fmt.Errorf("retire the import: %w", err)
	}
	if at == nil {
		return usecase.RetireImportOutput{}, errors.New("retire the import: it is not retired after it was")
	}
	return usecase.RetireImportOutput{RetiredAt: *at, Already: !now}, nil
}

// GetImportRetirement returns when the import was retired, or nil.
func (s *Service) GetImportRetirement(ctx context.Context) (*time.Time, error) {
	at, err := s.repo.RetiredAt(ctx)
	if err != nil {
		return nil, fmt.Errorf("whether the import is retired: %w", err)
	}
	return at, nil
}
