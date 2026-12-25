package dtos

import "github.com/SamPariat/roundup/services/auth-service/internal/domain"

// TokenPairToResponse maps a domain.TokenPair to a TokenPairResponse.
func TokenPairToResponse(p *domain.TokenPair) TokenPairResponse {
	return TokenPairResponse{
		AccessToken:           p.AccessToken,
		AccessTokenExpiresAt:  p.AccessTokenExpiresAt,
		RefreshToken:          p.RefreshToken,
		RefreshTokenExpiresAt: p.RefreshTokenExpiresAt,
	}
}

// ChallengeToResponse maps a domain.IssuedChallenge to a ChallengeResponse.
func ChallengeToResponse(c *domain.IssuedChallenge) ChallengeResponse {
	return ChallengeResponse{ChallengeToken: c.Token, Options: c.Options}
}

// SignupToResponse maps a domain.SignupResult to a SignupResponse.
func SignupToResponse(r *domain.SignupResult) SignupResponse {
	return SignupResponse{
		TokenPairResponse: TokenPairToResponse(&r.TokenPair),
		UserID:            r.UserID,
		RecoveryCode:      r.RecoveryCode,
	}
}

// LoginToResponse maps a domain.LoginResult to a LoginResponse.
func LoginToResponse(r *domain.LoginResult) LoginResponse {
	return LoginResponse{
		TokenPairResponse:        TokenPairToResponse(&r.TokenPair),
		UserID:                   r.UserID,
		AddPasskeyToken:          r.AddPasskeyToken,
		AddPasskeyTokenExpiresAt: r.AddPasskeyTokenExpiresAt,
	}
}

// PasskeyToResponse maps a domain.PasskeyInfo to a PasskeyResponse.
func PasskeyToResponse(p domain.PasskeyInfo) PasskeyResponse {
	return PasskeyResponse{ID: p.ID, Name: p.Name, CreatedAt: p.CreatedAt, LastUsedAt: p.LastUsedAt}
}

// PasskeysToResponse maps passkeys to a PasskeyListResponse; none is an empty
// array, not null.
func PasskeysToResponse(passkeys []domain.PasskeyInfo) PasskeyListResponse {
	list := make([]PasskeyResponse, len(passkeys))
	for i, p := range passkeys {
		list[i] = PasskeyToResponse(p)
	}

	return PasskeyListResponse{Passkeys: list}
}
