describe "widgets" do
  it "suggests" do
    get "/api/v1/widgets/suggest"
    expect(last_response).to be_ok
  end
end
