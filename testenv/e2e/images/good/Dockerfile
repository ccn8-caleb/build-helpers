# The image every target should deploy successfully: nginx serving a page
# that names the test run.
FROM public.ecr.aws/nginx/nginx:stable-alpine
ARG RUN_ID=local
RUN echo "bh e2e test run ${RUN_ID}" > /usr/share/nginx/html/index.html
