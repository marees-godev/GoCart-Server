package client

import (
	"context"
	"strings"

	userpb "github.com/marees-godev/GoCart-Server/contracts/protobuf/user"
)

type UserClient struct {
	client userpb.UserServiceClient
}

func NewUserClient(c userpb.UserServiceClient) *UserClient {
	return &UserClient{client: c}
}

func (u *UserClient) GetPhoneNumber(ctx context.Context, userID string) (string, error) {
	if u == nil || u.client == nil {
		return "", nil
	}
	resp, err := u.client.GetUser(ctx, &userpb.GetUserRequest{Id: userID})
	if err != nil || resp == nil || resp.GetUser() == nil {
		return "", err
	}
	return strings.TrimSpace(resp.GetUser().GetPhone()), nil
}
