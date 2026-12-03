package httpapi

import (
	"context"

	"timemachine/backend/internal/api/gen"
)

// GetEvaluation is GET /projects/{projectId}/evaluation (P2-19, §23.2): the project's evaluation
// metrics from stored data. A project that is not the caller's is 404, never its numbers.
func (s *Server) GetEvaluation(ctx context.Context, req gen.GetEvaluationRequestObject) (gen.GetEvaluationResponseObject, error) {
	if s.Evaluation == nil {
		return nil, ErrNotImplemented
	}
	if !sameProject(ctx, req.ProjectId) {
		return gen.GetEvaluation404JSONResponse{NotFoundJSONResponse: notFound(ctx, "project")}, nil
	}
	sum, err := s.Evaluation.Summary(ctx, req.ProjectId)
	if err != nil {
		return nil, err
	}
	out := gen.GetEvaluation200JSONResponse{
		ProjectId: sum.ProjectID, GeneratedAt: sum.GeneratedAt, Investigations: sum.Investigations,
		Rates: []gen.EvaluationRate{}, Distributions: []gen.EvaluationDistribution{}, Caveats: sum.Caveats,
	}
	for _, r := range sum.Rates {
		out.Rates = append(out.Rates, gen.EvaluationRate{
			Metric: gen.EvaluationRateMetric(r.Metric), Mode: gen.EvaluationRateMode(r.Mode), K: r.K, N: r.N,
			Rate: f32(r.Rate), CiLow: f32(r.CILow), CiHigh: f32(r.CIHigh), Statement: r.Statement,
		})
	}
	for _, d := range sum.Distributions {
		out.Distributions = append(out.Distributions, gen.EvaluationDistribution{
			Metric: gen.EvaluationDistributionMetric(d.Metric), Mode: gen.EvaluationDistributionMode(d.Mode),
			Unit: gen.EvaluationDistributionUnit(d.Unit), N: d.N,
			Median: f32(d.Median), Min: f32(d.Min), Max: f32(d.Max), P95: f32(d.P95), Statement: d.Statement,
		})
	}
	for _, g := range sum.NotMeasured {
		out.NotMeasured = append(out.NotMeasured, struct {
			Metric string `json:"metric"`
			Reason string `json:"reason"`
		}{Metric: g.Metric, Reason: g.Reason})
	}
	return out, nil
}

func f32(v *float64) *float32 {
	if v == nil {
		return nil
	}
	f := float32(*v)
	return &f
}
